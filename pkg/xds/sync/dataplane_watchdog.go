package sync

import (
	"context"
	"encoding/base64"
	"hash/fnv"

	"github.com/go-logr/logr"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"

	mesh_proto "github.com/kumahq/kuma/v3/api/mesh/v1alpha1"
	config_core "github.com/kumahq/kuma/v3/pkg/config/core"
	"github.com/kumahq/kuma/v3/pkg/core"
	core_mesh "github.com/kumahq/kuma/v3/pkg/core/resources/apis/mesh"
	meshidentity_api "github.com/kumahq/kuma/v3/pkg/core/resources/apis/meshidentity/api/v1alpha1"
	core_manager "github.com/kumahq/kuma/v3/pkg/core/resources/manager"
	core_model "github.com/kumahq/kuma/v3/pkg/core/resources/model"
	core_xds "github.com/kumahq/kuma/v3/pkg/core/xds"
	envoy_admin_tls "github.com/kumahq/kuma/v3/pkg/envoy/admin/tls"
	util_tls "github.com/kumahq/kuma/v3/pkg/tls"
	xds_auth "github.com/kumahq/kuma/v3/pkg/xds/auth"
	"github.com/kumahq/kuma/v3/pkg/xds/cache/mesh"
	xds_context "github.com/kumahq/kuma/v3/pkg/xds/context"
	xds_metrics "github.com/kumahq/kuma/v3/pkg/xds/metrics"
	otelstatus "github.com/kumahq/kuma/v3/pkg/xds/otel/status"
)

type DataplaneWatchdogDependencies struct {
	DataplaneProxyBuilder *DataplaneProxyBuilder
	DataplaneReconciler   SnapshotReconciler
	EnvoyCpCtx            *xds_context.ControlPlaneContext
	MeshCache             *mesh.Cache
	ResManager            core_manager.ReadOnlyResourceManager
	OtelStatusCache       *otelstatus.Cache
	XdsMetrics            *xds_metrics.Metrics
	Environment           config_core.EnvironmentType
}

type Status string

var (
	SkipStatus      Status = "skip"
	GeneratedStatus Status = "generated"
	ChangedStatus   Status = "changed"
)

type SyncResult struct {
	ProxyType mesh_proto.ProxyType
	Status    Status
}

type DataplaneWatchdog struct {
	DataplaneWatchdogDependencies
	key core_model.ResourceKey
	log logr.Logger

	// state of watchdog
	lastHash       string // last Mesh hash that was used to **successfully** generate Reconcile Envoy config
	envoyAdminMTLS *core_xds.ServerSideMTLSCerts
	dpAddress      string
	xdsMeta        *core_xds.DataplaneMetadata
	// used by MeshIdentity
	workloadIdentity    *core_xds.WorkloadIdentity
	lastIdentityHash    string // last Hash of MeshIdentities
	lastIdentityRefusal string // last reason a selected identity was not issued, to log it once
	lastOtelStatus      *mesh_proto.DataplaneInsight_OpenTelemetry
	otelStatusSynced    bool
}

func NewDataplaneWatchdog(deps DataplaneWatchdogDependencies, meta *core_xds.DataplaneMetadata, dpKey core_model.ResourceKey) *DataplaneWatchdog {
	return &DataplaneWatchdog{
		DataplaneWatchdogDependencies: deps,
		key:                           dpKey,
		log:                           core.Log.WithName("xds").WithValues("key", dpKey),
		xdsMeta:                       meta,
	}
}

func (d *DataplaneWatchdog) Sync(ctx context.Context) (SyncResult, error) {
	return d.syncDataplane(ctx)
}

func (d *DataplaneWatchdog) Cleanup() error {
	proxyID := core_xds.FromResourceKey(d.key)
	d.EnvoyCpCtx.IdentityManager.Cleanup(d.key)
	d.lastOtelStatus = nil
	d.otelStatusSynced = false
	d.OtelStatusCache.Set(d.key, nil)
	return d.DataplaneReconciler.Clear(&proxyID)
}

// syncDataplane syncs state of the Dataplane.
// It uses Mesh Hash to decide if we need to regenerate configuration or not.
func (d *DataplaneWatchdog) syncDataplane(ctx context.Context) (SyncResult, error) {
	meshCtx, err := d.MeshCache.GetMeshContext(ctx, d.key.Mesh)
	if err != nil {
		return SyncResult{}, errors.Wrap(err, "could not get mesh context")
	}
	result := SyncResult{
		ProxyType: mesh_proto.DataplaneProxyType,
	}

	var dpp *core_mesh.DataplaneResource
	var found bool
	if dpp, found = meshCtx.DataplanesByName[d.key.Name]; !found {
		d.log.Info("Dataplane object not found. Can't regenerate XDS configuration. It's expected during Kubernetes namespace termination. " +
			"If it persists it's a bug.")
		result.Status = SkipStatus
		return result, nil
	}

	syncForConfig := meshCtx.Hash != d.lastHash // check if we need to regenerate config because Kuma policies has changed.
	identity := d.authorizeIdentity(ctx, d.EnvoyCpCtx.IdentityManager.SelectedIdentity(dpp, meshCtx.Resources.MeshIdentities().Items), dpp)
	identityHash := base64.StdEncoding.EncodeToString(hashMeshIdentity(identity, d.renderSpiffeID(identity, dpp)))
	syncIdentity := identityHash != d.lastIdentityHash ||
		// check if is expired
		(d.workloadIdentity != nil && d.workloadIdentity.ManagementMode == core_xds.KumaManagementMode && d.workloadIdentity.ExpiringSoon()) ||
		(d.workloadIdentity != nil && identity == nil) // check if someone changed identity and it doesn't target the dpp anymore
	if !syncForConfig && !syncIdentity {
		result.Status = SkipStatus
		return result, nil
	}
	if syncForConfig {
		d.log.V(1).Info("snapshot hash updated, reconcile", "prev", d.lastHash, "current", meshCtx.Hash)
	}
	if syncIdentity {
		d.log.V(1).Info("config generation based on identity change, reconcile")
	}

	envoyCtx := &xds_context.Context{
		ControlPlane: d.EnvoyCpCtx,
		Mesh:         meshCtx,
	}
	if _, found := meshCtx.DataplanesByName[d.key.Name]; !found {
		d.log.Info("Dataplane object not found. Can't regenerate XDS configuration. It's expected during Kubernetes namespace termination. " +
			"If it persists it's a bug.")
		result.Status = SkipStatus
		return result, nil
	}
	proxy, err := d.DataplaneProxyBuilder.Build(ctx, d.key, d.xdsMeta, meshCtx)
	if err != nil {
		return SyncResult{}, errors.Wrap(err, "could not build dataplane proxy")
	}
	proxy.WorkloadIdentityRequired = identity != nil
	if syncIdentity {
		identity, err := d.EnvoyCpCtx.IdentityManager.GetWorkloadIdentity(ctx, proxy, identity)
		if err != nil {
			return SyncResult{}, errors.Wrap(err, "could not get identity")
		}
		d.workloadIdentity = identity
		if d.XdsMetrics != nil && identity != nil && identity.ExpirationTime != nil {
			d.XdsMetrics.CertExpirationTimestamp.
				WithLabelValues(d.key.Mesh).
				Set(float64(identity.ExpirationTime.Unix()))
		}
	}
	if d.workloadIdentity != nil {
		proxy.WorkloadIdentity = d.workloadIdentity
	}
	networking := proxy.Dataplane.Spec.Networking
	envoyAdminMTLS, err := d.getEnvoyAdminMTLS(ctx, networking.Address)
	if err != nil {
		return SyncResult{}, errors.Wrap(err, "could not get Envoy Admin mTLS certs")
	}
	proxy.EnvoyAdminMTLSCerts = envoyAdminMTLS
	changed, err := d.DataplaneReconciler.Reconcile(ctx, *envoyCtx, proxy)
	if err != nil {
		return SyncResult{}, errors.Wrap(err, "could not reconcile")
	}
	if syncForConfig && d.XdsMetrics != nil {
		d.XdsMetrics.DataplaneConfigRegenerated.WithLabelValues(d.key.Mesh).Inc()
	}
	d.lastHash = meshCtx.Hash
	d.lastIdentityHash = identityHash

	d.syncOtelStatus(proxy.OtelPipeBackends)

	if changed {
		result.Status = ChangedStatus
	} else {
		result.Status = GeneratedStatus
	}
	return result, nil
}

func (d *DataplaneWatchdog) syncOtelStatus(backends *core_xds.OtelPipeBackends) bool {
	if d.OtelStatusCache == nil {
		return false
	}

	var all []core_xds.OtelPipeBackend
	if backends != nil && !backends.Empty() {
		all = backends.All()
	}

	status := otelstatus.Build(all)

	if d.otelStatusSynced && proto.Equal(status, d.lastOtelStatus) {
		return false
	}

	d.lastOtelStatus = status
	d.otelStatusSynced = true
	d.OtelStatusCache.Set(d.key, status)

	return true
}

// authorizeIdentity drops an identity the stream's credential doesn't vouch for.
// A stream authenticates once, but identities are issued whenever a MeshIdentity
// or the Dataplane changes, so the binding is re-checked on every sync.
func (d *DataplaneWatchdog) authorizeIdentity(ctx context.Context, identity *meshidentity_api.MeshIdentityResource, dpp *core_mesh.DataplaneResource) *meshidentity_api.MeshIdentityResource {
	if identity == nil {
		return nil
	}
	err := d.validateIdentityBinding(ctx, identity, dpp)
	refusal := ""
	if err != nil {
		refusal = err.Error()
	}
	if refusal != "" && refusal != d.lastIdentityRefusal {
		d.log.Info("not issuing a workload identity", "identity", identity.GetMeta().GetName(), "reason", refusal)
	}
	d.lastIdentityRefusal = refusal
	if err != nil {
		return nil
	}
	return identity
}

func (d *DataplaneWatchdog) validateIdentityBinding(ctx context.Context, identity *meshidentity_api.MeshIdentityResource, dpp *core_mesh.DataplaneResource) error {
	binding, ok := xds_auth.BindingFromContext(ctx)
	if !ok {
		return errors.New("the xDS stream has no authentication binding")
	}
	// A render error is left to issuance, which renders the same inputs and fails too.
	_, read, _ := identity.RenderSpiffeID(dpp.GetMeta(), d.EnvoyCpCtx.Zone, d.Environment)
	return xds_auth.ValidateIdentityLabels(binding, dpp.Meta.GetLabels(), read)
}

// renderSpiffeID returns the SPIFFE ID the identity issues to dpp, or "" when
// there is no identity or the render fails (issuance reports that error).
func (d *DataplaneWatchdog) renderSpiffeID(identity *meshidentity_api.MeshIdentityResource, dpp *core_mesh.DataplaneResource) string {
	if identity == nil {
		return ""
	}
	spiffeID, _, _ := identity.RenderSpiffeID(dpp.GetMeta(), d.EnvoyCpCtx.Zone, d.Environment)
	return spiffeID
}

func hashMeshIdentity(identity *meshidentity_api.MeshIdentityResource, spiffeID string) []byte {
	hasher := fnv.New128a()
	if identity != nil {
		// XDSHash covers readiness, so dataplanes resync when a MeshIdentity
		// becomes initialized and workload identity can finally be issued.
		_, _ = hasher.Write(identity.XDSHash())
		// The SPIFFE ID can be templated from Dataplane labels, so a label
		// change has to reissue the certificate even if the MeshIdentity didn't change.
		_, _ = hasher.Write([]byte(spiffeID))
	}
	return hasher.Sum(nil)
}

func (d *DataplaneWatchdog) getEnvoyAdminMTLS(ctx context.Context, address string) (core_xds.ServerSideMTLSCerts, error) {
	if d.envoyAdminMTLS == nil || d.dpAddress != address {
		ca, err := envoy_admin_tls.LoadCA(ctx, d.ResManager)
		if err != nil {
			return core_xds.ServerSideMTLSCerts{}, errors.Wrap(err, "could not load the CA")
		}
		caPair, err := util_tls.ToKeyPair(ca.PrivateKey, ca.Certificate[0])
		if err != nil {
			return core_xds.ServerSideMTLSCerts{}, err
		}
		serverPair, err := envoy_admin_tls.GenerateServerCert(ca, address)
		if err != nil {
			return core_xds.ServerSideMTLSCerts{}, errors.Wrap(err, "could not generate server certificate")
		}

		envoyAdminMTLS := core_xds.ServerSideMTLSCerts{
			CaPEM:      caPair.CertPEM,
			ServerPair: serverPair,
		}
		// cache the Envoy Admin MTLS and dp address, so we
		// 1) don't have to do I/O on every sync
		// 2) have a stable certs = stable Envoy config
		// This means that if we want to change Envoy Admin CA, we need to restart all CP instances.
		// Additionally, we need to trigger cert generation when DP address has changed without DP reconnection.
		d.envoyAdminMTLS = &envoyAdminMTLS
		d.dpAddress = address
	}
	return *d.envoyAdminMTLS, nil
}
