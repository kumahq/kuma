package v3

import (
	"context"
	"encoding/binary"
	"fmt"
	"hash"

	"github.com/cespare/xxhash/v2"
	envoy_cluster "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	envoy_core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_types "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	envoy_cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	envoy_resource "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/pkg/errors"

	"github.com/kumahq/kuma/v3/pkg/core"
	model "github.com/kumahq/kuma/v3/pkg/core/xds"
	"github.com/kumahq/kuma/v3/pkg/util/maps"
	util_xds "github.com/kumahq/kuma/v3/pkg/util/xds"
	"github.com/kumahq/kuma/v3/pkg/xds/cache/cla"
	xds_context "github.com/kumahq/kuma/v3/pkg/xds/context"
	"github.com/kumahq/kuma/v3/pkg/xds/generator"
	xds_hooks "github.com/kumahq/kuma/v3/pkg/xds/hooks"
	xds_metrics "github.com/kumahq/kuma/v3/pkg/xds/metrics"
	xds_sync "github.com/kumahq/kuma/v3/pkg/xds/sync"
)

var reconcileLog = core.Log.WithName("xds").WithName("reconcile")

// resourceTypeNames are the metric label values for each snapshot resource index.
var resourceTypeNames = [envoy_types.UnknownType]string{
	envoy_types.Endpoint:        "Endpoint",
	envoy_types.Cluster:         "Cluster",
	envoy_types.Route:           "Route",
	envoy_types.ScopedRoute:     "ScopedRoute",
	envoy_types.VirtualHost:     "VirtualHost",
	envoy_types.Listener:        "Listener",
	envoy_types.Secret:          "Secret",
	envoy_types.Runtime:         "Runtime",
	envoy_types.ExtensionConfig: "ExtensionConfig",
	envoy_types.RateLimitConfig: "RateLimitConfig",
}

var _ xds_sync.SnapshotReconciler = &reconciler{}

type reconciler struct {
	generator      snapshotGenerator
	cacher         snapshotCacher
	statsCallbacks util_xds.StatsCallbacks
	metrics        *xds_metrics.Metrics
}

func (r *reconciler) Clear(proxyId *model.ProxyId) error {
	nodeId := &envoy_core.Node{Id: proxyId.String()}
	r.clearUndeliveredConfigStats(nodeId)
	r.cacher.Clear(nodeId)
	return nil
}

func (r *reconciler) clearUndeliveredConfigStats(nodeId *envoy_core.Node) {
	snap, err := r.cacher.Get(nodeId)
	if err != nil {
		return // already cleared
	}
	for i, res := range snap.Resources {
		if res.Version != "" {
			r.statsCallbacks.DiscardConfig(nodeId.Id + res.Version)
		}
		if typeURL := resourceTypeURL(i); typeURL != "" {
			r.statsCallbacks.DiscardConfig(nodeId.Id + typeURL)
		}
	}
}

func (r *reconciler) Reconcile(ctx context.Context, xdsCtx xds_context.Context, proxy *model.Proxy) (bool, error) {
	node := &envoy_core.Node{Id: proxy.Id.String()}
	snapshot, err := r.generator.GenerateSnapshot(ctx, xdsCtx, proxy)
	if err != nil {
		return false, errors.Wrapf(err, "failed to generate a snapshot")
	}

	// To avoid assigning a new version every time, compute stable content
	// hashes per resource type and compare against the previous snapshot.
	previous, err := r.cacher.Get(node)
	if err != nil {
		previous = &envoy_cache.Snapshot{}
	}

	snapshot, changed, err := autoVersion(previous, snapshot)
	if err != nil {
		return false, errors.Wrap(err, "failed to compute snapshot versions")
	}

	resKey := proxy.Id.ToResourceKey()
	log := reconcileLog.WithValues("proxyName", resKey.Name, "mesh", resKey.Mesh)

	// Validate the resources we reconciled before sending them
	// to Envoy. This ensures that we have as much in-band error
	// information as possible, which is especially useful for tests
	// that don't actually program an Envoy instance.
	if len(changed) == 0 {
		log.V(1).Info("config is the same")
		return false, nil
	}

	for _, resources := range snapshot.Resources {
		for name, resource := range resources.Items {
			if err := validateResource(resource.Resource); err != nil {
				return false, errors.Wrapf(err, "invalid resource %q", name)
			}
		}
	}

	if err := snapshot.Consistent(); err != nil {
		return false, errors.Wrap(err, "inconsistent snapshot")
	}
	log.Info("config has changed", "versions", versionStrings(changed))

	if err := r.cacher.Cache(ctx, node, snapshot); err != nil {
		return false, errors.Wrap(err, "failed to store snapshot")
	}

	if r.metrics != nil {
		for i, resources := range snapshot.Resources {
			name := resourceTypeNames[i]
			if name == "" || len(resources.Items) == 0 {
				continue
			}
			r.metrics.SnapshotResources.WithLabelValues(name).Observe(float64(len(resources.Items)))
		}
	}

	for _, version := range changed {
		if version.version != "" {
			// Content hashes aren't node-seeded, so two nodes can share a
			// version string for a resource type; prefix with nodeId so the
			// delivery-metric queue doesn't cross-match between them.
			r.statsCallbacks.ConfigReadyForDelivery(node.Id + version.version)
		}
		if version.typeURL != "" {
			r.statsCallbacks.ConfigReadyForDelivery(node.Id + version.typeURL)
		}
	}
	return true, nil
}

func validateResource(r envoy_types.Resource) error {
	switch v := r.(type) {
	// Newer go-control-plane versions have `ValidateAll()` method, that accumulates as many validation errors as possible.
	case interface{ ValidateAll() error }:
		return v.ValidateAll()
	// Older go-control-plane stops validation at the first error.
	case interface{ Validate() error }:
		return v.Validate()
	default:
		return nil
	}
}

// autoVersion computes deterministic xxHash64 content hashes for each resource
// type in n.
// Empty slots keep version "" unless they are clearing a previously non-empty
// slot, in which case they get a deterministic clear version so Envoy observes
// the removal.
// The cluster version is folded into the endpoint version when endpoints are
// non-empty to force EDS re-push on cluster changes (prevents warming stalls).
// Returns the versions that changed relative to old.
func autoVersion(old, n *envoy_cache.Snapshot) (*envoy_cache.Snapshot, []changedVersion, error) {
	marshaled := make([]map[string]envoy_types.MarshaledResource, len(n.Resources))
	for i := range n.Resources {
		ver, m, err := resourcesVersion(n.Resources[i].Items)
		if err != nil {
			return nil, nil, errors.Wrapf(err, "failed to hash resources for type %d", i)
		}
		if ver == "" && old.Resources[i].Version != "" {
			ver = emptyResourcesVersion()
		}
		n.Resources[i].Version = ver
		marshaled[i] = m
	}

	// Fold cluster version into endpoint version so that a cluster change
	// forces an EDS re-push even when endpoint content is identical.
	// Only when endpoints are non-empty; empty slots stay at "".
	if ep := n.Resources[envoy_types.Endpoint].Version; ep != "" {
		n.Resources[envoy_types.Endpoint].Version = mixVersions(ep, n.Resources[envoy_types.Cluster].Version)
	}

	if err := constructVersionMap(n, marshaled); err != nil {
		return nil, nil, err
	}

	var changed []changedVersion
	for i, resource := range n.Resources {
		if old.Resources[i].Version != resource.Version {
			changed = append(changed, changedVersion{
				version: resource.Version,
				typeURL: resourceTypeURL(i),
			})
		}
	}

	return n, changed, nil
}

type changedVersion struct {
	version string
	typeURL string
}

func versionStrings(changed []changedVersion) []string {
	versions := make([]string, 0, len(changed))
	for _, version := range changed {
		versions = append(versions, fmt.Sprintf("%s=%s", version.typeURL, version.version))
	}
	return versions
}

// resourcesVersion returns a hex xxHash64 hash over sorted resource names and
// their deterministic proto serializations, along with the serializations
// themselves so callers don't have to marshal the same resources again.
// Returns "" for empty slots so that two empty slots compare equal without
// versioning.
func resourcesVersion(items map[string]envoy_types.ResourceWithTTL) (string, map[string]envoy_types.MarshaledResource, error) {
	if len(items) == 0 {
		return "", nil, nil
	}
	marshaled := make(map[string]envoy_types.MarshaledResource, len(items))
	h := xxhash.New()
	for _, key := range maps.SortedKeys(items) {
		writeHashField(h, []byte(key))
		b, ok := cla.Marshaled(items[key].Resource)
		if !ok {
			var err error
			if b, err = envoy_cache.MarshalResource(items[key].Resource); err != nil {
				return "", nil, err
			}
		}
		marshaled[key] = b
		writeHashField(h, b)
	}
	return formatHash(h.Sum64()), marshaled, nil
}

func constructVersionMap(s *envoy_cache.Snapshot, marshaled []map[string]envoy_types.MarshaledResource) error {
	s.VersionMap = make(map[string]map[string]string)

	for i, resources := range s.Resources {
		typeURL := resourceTypeURL(i)
		if typeURL == "" {
			continue
		}

		s.VersionMap[typeURL] = make(map[string]string, len(resources.Items))
		for name, resource := range resources.Items {
			b, ok := marshaled[i][name]
			if !ok {
				var err error
				b, err = envoy_cache.MarshalResource(resource.Resource)
				if err != nil {
					return err
				}
			}
			s.VersionMap[typeURL][envoy_cache.GetResourceName(resource.Resource)] = envoy_cache.HashResource(b)
		}
	}

	// Mix in only the owning cluster's hash: a changed cluster must get its CLA
	// re-sent to finish warming, while CLAs of unchanged clusters stay put.
	clusterVersions := s.VersionMap[resourceTypeURL(int(envoy_types.Cluster))]
	endpointVersions := s.VersionMap[resourceTypeURL(int(envoy_types.Endpoint))]
	for name, resource := range s.Resources[envoy_types.Cluster].Items {
		c, ok := resource.Resource.(*envoy_cluster.Cluster)
		if !ok {
			continue
		}
		if endpointVersion, ok := endpointVersions[edsResourceName(c)]; ok {
			endpointVersions[edsResourceName(c)] = mixVersions(endpointVersion, clusterVersions[name])
		}
	}

	return nil
}

func edsResourceName(c *envoy_cluster.Cluster) string {
	if serviceName := c.GetEdsClusterConfig().GetServiceName(); serviceName != "" {
		return serviceName
	}
	return c.GetName()
}

// resourceTypeURL maps a snapshot resource index to its type URL, returning ""
// for indexes that don't correspond to a known xDS type.
func resourceTypeURL(i int) string {
	typeURL, err := envoy_cache.GetResponseTypeURL(envoy_types.ResponseType(i))
	if err != nil {
		return ""
	}
	return typeURL
}

// mixVersions combines two version strings into a single xxHash64 hash.
func mixVersions(a, b string) string {
	h := xxhash.New()
	writeHashField(h, []byte(a))
	writeHashField(h, []byte(b))
	return formatHash(h.Sum64())
}

func emptyResourcesVersion() string {
	h := xxhash.New()
	writeHashField(h, nil)
	return formatHash(h.Sum64())
}

func writeHashField(h hash.Hash, b []byte) {
	var lenBuf [8]byte
	binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(b)))
	h.Write(lenBuf[:])
	h.Write(b)
}

func formatHash(sum uint64) string {
	return fmt.Sprintf("%016x", sum)
}

type snapshotGenerator interface {
	GenerateSnapshot(context.Context, xds_context.Context, *model.Proxy) (*envoy_cache.Snapshot, error)
}

type TemplateSnapshotGenerator struct {
	ResourceSetHooks []xds_hooks.ResourceSetHook
}

func (s *TemplateSnapshotGenerator) GenerateSnapshot(ctx context.Context, xdsCtx xds_context.Context, proxy *model.Proxy) (*envoy_cache.Snapshot, error) {
	rs, err := generator.NewDefaultProxyProfile().Generate(ctx, model.NewResourceSet(), xdsCtx, proxy)
	if err != nil {
		return nil, err
	}
	for _, hook := range s.ResourceSetHooks {
		if err := hook.Modify(rs, xdsCtx, proxy); err != nil {
			return nil, errors.Wrapf(err, "could not apply hook %T", hook)
		}
	}

	version := "" // empty value is a sign to other components to generate the version automatically
	resources := map[envoy_resource.Type][]envoy_types.Resource{}

	for _, resourceType := range rs.ResourceTypes() {
		resources[resourceType] = append(resources[resourceType], rs.ListOf(resourceType).Payloads()...)
	}

	return envoy_cache.NewSnapshot(version, resources)
}

type snapshotCacher interface {
	Get(*envoy_core.Node) (*envoy_cache.Snapshot, error)
	Cache(context.Context, *envoy_core.Node, *envoy_cache.Snapshot) error
	Clear(*envoy_core.Node)
}

type simpleSnapshotCacher struct {
	hasher envoy_cache.NodeHash
	store  envoy_cache.SnapshotCache
}

func (s *simpleSnapshotCacher) Get(node *envoy_core.Node) (*envoy_cache.Snapshot, error) {
	snap, err := s.store.GetSnapshot(s.hasher.ID(node))
	if snap != nil {
		snapshot, ok := snap.(*envoy_cache.Snapshot)
		if !ok {
			return nil, errors.New("couldn't convert snapshot from cache to envoy Snapshot")
		}
		return snapshot, nil
	}
	return nil, err
}

func (s *simpleSnapshotCacher) Cache(ctx context.Context, node *envoy_core.Node, snapshot *envoy_cache.Snapshot) error {
	return s.store.SetSnapshot(ctx, s.hasher.ID(node), snapshot)
}

func (s *simpleSnapshotCacher) Clear(node *envoy_core.Node) {
	s.store.ClearSnapshot(s.hasher.ID(node))
}
