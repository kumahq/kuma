package controllers

import (
	"context"
	"fmt"
	"maps"
	"reflect"

	"github.com/pkg/errors"
	kube_core "k8s.io/api/core/v1"
	kube_client "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	mesh_proto "github.com/kumahq/kuma/v3/api/mesh/v1alpha1"
	config_core "github.com/kumahq/kuma/v3/pkg/config/core"
	"github.com/kumahq/kuma/v3/pkg/core"
	core_mesh "github.com/kumahq/kuma/v3/pkg/core/resources/apis/mesh"
	resource_labels "github.com/kumahq/kuma/v3/pkg/core/resources/labels"
	"github.com/kumahq/kuma/v3/pkg/core/resources/model"
	k8s_common "github.com/kumahq/kuma/v3/pkg/plugins/common/k8s"
	mesh_k8s "github.com/kumahq/kuma/v3/pkg/plugins/resources/k8s/native/api/v1alpha1"
	"github.com/kumahq/kuma/v3/pkg/plugins/runtime/k8s/metadata"
	tproxy_k8s "github.com/kumahq/kuma/v3/pkg/transparentproxy/kubernetes"
	"github.com/kumahq/kuma/v3/pkg/util/pointer"
	util_proto "github.com/kumahq/kuma/v3/pkg/util/proto"
)

var converterLog = core.Log.WithName("discovery").WithName("k8s").WithName("pod-to-dataplane-converter")

type PodConverter struct {
	NodeGetter        kube_client.Reader
	ResourceConverter k8s_common.Converter
	InboundConverter  InboundConverter
	Zone              string
	SystemNamespace   string
	Mode              config_core.CpMode
	WorkloadLabels    []string
}

func (p *PodConverter) PodToDataplane(
	ctx context.Context,
	dataplane *mesh_k8s.Dataplane,
	pod *kube_core.Pod,
	services []*kube_core.Service,
	mesh *core_mesh.MeshResource,
) error {
	logger := converterLog.WithValues("Dataplane.name", dataplane.Name, "Pod.name", pod.Name)
	previousMesh := dataplane.Mesh
	dataplane.Mesh = mesh.Meta.GetName()
	dataplaneProto, err := p.dataplaneFor(pod, services)
	if err != nil {
		return err
	}
	currentSpec, err := dataplane.GetSpec()
	if err != nil {
		return err
	}
	// we need to validate if the labels have changed
	workloadName := computeWorkloadName(pod.Labels, p.WorkloadLabels, pod.Spec.ServiceAccountName)
	nodeLabels, err := p.InboundConverter.getNodeLabelsToCopy(ctx, pod.Spec.NodeName)
	if err != nil {
		return err
	}

	labels, err := resource_labels.Compute(resource_labels.Write{
		Descriptor:     core_mesh.DataplaneResourceTypeDescriptor,
		Spec:           dataplaneProto,
		Namespace:      resource_labels.NewNamespace(pod.Namespace, pod.Namespace == p.SystemNamespace),
		Mesh:           dataplane.Mesh,
		DisplayName:    dataplane.Name,
		Labels:         mergeLabels(pod.Labels, nodeLabels),
		ServiceAccount: pod.Spec.ServiceAccountName,
		Workload:       workloadName,
	}, resource_labels.ControlPlane{Mode: p.Mode, Zone: p.Zone, IsK8s: true})
	if err != nil {
		return err
	}
	if model.Equal(currentSpec, dataplaneProto) && previousMesh == dataplane.Mesh && reflect.DeepEqual(labels, dataplane.GetLabels()) {
		logger.V(1).Info("resource hasn't changed, skip")
		return nil
	}
	dataplane.SetSpec(dataplaneProto)
	dataplane.SetLabels(labels)
	return nil
}

func processReachableBackendRefs(refs ReachableBackendRefs) []*mesh_proto.Dataplane_Networking_TransparentProxying_ReachableBackendRef {
	var result []*mesh_proto.Dataplane_Networking_TransparentProxying_ReachableBackendRef

	for _, ref := range refs.Refs {
		backendRef := &mesh_proto.Dataplane_Networking_TransparentProxying_ReachableBackendRef{
			Kind:   ref.Kind,
			Labels: ref.Labels,
		}

		if ref.Port != nil {
			backendRef.Port = util_proto.UInt32(pointer.Deref(ref.Port))
		}

		result = append(result, backendRef)
	}

	return result
}

func (p *PodConverter) dataplaneFor(
	pod *kube_core.Pod,
	services []*kube_core.Service,
) (*mesh_proto.Dataplane, error) {
	dataplane := &mesh_proto.Dataplane{Networking: &mesh_proto.Dataplane_Networking{}}
	annotations := metadata.Annotations(pod.Annotations)

	var tp mesh_proto.Dataplane_Networking_TransparentProxying

	// Read directAccessServices and reachableBackends whenever the user set the
	// annotations, independent of how transparent proxy is delivered. These are
	// user-provided outbound settings turned into live Envoy config, so gating
	// them behind the injector's transparent-proxy-config annotation would drop
	// them from pods injected by an older control plane until restart, silently
	// widening outbounds and breaking direct access.
	if v, exist := annotations.GetList(metadata.KumaDirectAccess); exist {
		tp.DirectAccessServices = v
	}

	if v, exist := annotations.GetString(metadata.KumaReachableBackends); exist {
		var refs ReachableBackendRefs
		// strict, so refs still using the removed name/namespace fields fail loudly
		if err := yaml.UnmarshalStrict([]byte(v), &refs); err != nil {
			return nil, errors.Wrapf(err, "cannot parse, %s has invalid format", metadata.KumaReachableBackends)
		}
		// proto cannot tell omitted labels from empty ones, so require `labels: {}` here to select every backend
		for i, ref := range refs.Refs {
			if ref.Labels == nil {
				return nil, errors.Errorf("%s: refs[%d].labels is required, use {} to select every %s", metadata.KumaReachableBackends, i, ref.Kind)
			}
		}

		tp.ReachableBackends = &mesh_proto.Dataplane_Networking_TransparentProxying_ReachableBackends{
			Refs: processReachableBackendRefs(refs),
		}
	}

	// Only a pod injected before 3.0 carries these, and only such a pod needs
	// them: its sidecar reports no transparent proxy configuration of its own.
	if v, ok, err := annotations.GetUint32(metadata.KumaTransparentProxyingInboundPortAnnotation); err != nil {
		return nil, err
	} else if ok {
		tp.RedirectPortInbound = v //nolint:staticcheck // deprecated on purpose
	}

	if v, ok, err := annotations.GetUint32(metadata.KumaTransparentProxyingOutboundPortAnnotation); err != nil {
		return nil, err
	} else if ok {
		tp.RedirectPortOutbound = v //nolint:staticcheck // deprecated on purpose
	}

	// Avoid setting an empty TransparentProxying object by checking if any fields are set.
	// Only assign it if at least one relevant field has a non-zero or non-nil value.
	if tp.DirectAccessServices != nil ||
		tp.ReachableBackends != nil ||
		tp.GetRedirectPortInbound() != 0 || //nolint:staticcheck // deprecated on purpose
		tp.GetRedirectPortOutbound() != 0 { //nolint:staticcheck // deprecated on purpose
		dataplane.Networking.TransparentProxying = &tp
	}

	dataplane.Networking.Address = pod.Status.PodIP

	var regularServices, zoneProxyServices []*kube_core.Service
	for _, svc := range services {
		if _, ok := svc.Labels[metadata.KumaZoneProxyTypeLabel]; ok {
			zoneProxyServices = append(zoneProxyServices, svc)
		} else {
			regularServices = append(regularServices, svc)
		}
	}

	// Skip inbound generation entirely when the pod is zone-proxy-only
	// (has zone proxy services but no regular services) to avoid the
	// serviceless inbound fallback in InboundInterfacesFor.
	if len(regularServices) > 0 || len(zoneProxyServices) == 0 {
		inbounds := p.InboundConverter.InboundInterfacesFor(pod, regularServices)

		excluded, err := excludedInboundPorts(annotations)
		if err != nil {
			return nil, err
		}
		dataplane.Networking.Inbound = dropExcludedInbounds(inbounds, excluded)
	}

	// portSvc tracks which service already claimed each address:port to produce
	// actionable conflict messages instead of generic validator errors.
	type portEntry struct {
		svcName string
		typ     mesh_proto.Dataplane_Networking_Listener_Type
	}
	portSvc := map[string]portEntry{}
	for _, zpSvc := range zoneProxyServices {
		listeners, lErr := ListenersForService(pod, zpSvc)
		if lErr != nil {
			return nil, lErr
		}
		for _, l := range listeners {
			key := fmt.Sprintf("%s:%d", l.Address, l.Port)
			if existing, ok := portSvc[key]; ok {
				if existing.typ != l.Type {
					return nil, errors.Errorf("conflicting listener types on port %d: services %q and %q have different %s labels, please remove one of the Services",
						l.Port, existing.svcName, zpSvc.Name, metadata.KumaZoneProxyTypeLabel)
				}
				converterLog.V(1).Info("duplicate zone proxy services on the same port: ignoring the second service",
					"service", existing.svcName, "ignoredService", zpSvc.Name, "port", l.Port)
				continue
			}
			portSvc[key] = portEntry{zpSvc.Name, l.Type}
			dataplane.Networking.Listeners = append(dataplane.Networking.Listeners, l)
		}
	}

	// Zone-proxy-only dataplane: no inbounds, but has listeners. Set empty
	// reachable_backends so Envoy generates no outbound cluster config.
	if len(dataplane.Networking.Inbound) == 0 && len(dataplane.Networking.Listeners) > 0 {
		if dataplane.Networking.TransparentProxying == nil {
			dataplane.Networking.TransparentProxying = &mesh_proto.Dataplane_Networking_TransparentProxying{}
		}
		if dataplane.Networking.TransparentProxying.ReachableBackends == nil {
			dataplane.Networking.TransparentProxying.ReachableBackends = &mesh_proto.Dataplane_Networking_TransparentProxying_ReachableBackends{}
		}
	}

	adminPort, exist, err := annotations.GetUint32(metadata.KumaEnvoyAdminPort)
	if err != nil {
		return nil, err
	}
	if exist {
		dataplane.Networking.Admin = &mesh_proto.EnvoyAdmin{Port: adminPort}
	}

	return dataplane, nil
}

// excludedInboundPorts reports the ports the injector kept out of inbound
// redirection, read from the transparent proxy configuration it wrote onto the
// Pod. A Pod injected by an older control plane carries no such annotation, so
// nothing is excluded and its inbounds are generated as before.
func excludedInboundPorts(annotations metadata.Annotations) (map[uint32]struct{}, error) {
	if v, exists := annotations.GetString(metadata.KumaTrafficTransparentProxyConfig); !exists || v == "" {
		return nil, nil
	}

	cfg, err := tproxy_k8s.ConfigFromAnnotations(annotations)
	if err != nil {
		return nil, err
	}

	excluded := map[uint32]struct{}{}
	for _, port := range cfg.Redirect.Inbound.ExcludePorts {
		excluded[uint32(port)] = struct{}{}
	}
	return excluded, nil
}

// dropExcludedInbounds removes the inbounds Envoy never receives traffic on.
// An inbound on an excluded port would advertise a port Envoy does not serve,
// so clients would open mTLS connections against the workload's own listener.
func dropExcludedInbounds(
	inbounds []*mesh_proto.Dataplane_Networking_Inbound,
	excluded map[uint32]struct{},
) []*mesh_proto.Dataplane_Networking_Inbound {
	if len(excluded) == 0 {
		return inbounds
	}

	var kept []*mesh_proto.Dataplane_Networking_Inbound
	for _, inbound := range inbounds {
		if _, ok := excluded[inbound.GetPort()]; ok {
			continue
		}
		kept = append(kept, inbound)
	}
	return kept
}

// mergeLabels doesn't take the labels of the existing Dataplane: a label removed
// from the Pod or the Node can't be told apart from one added to the Dataplane.
func mergeLabels(labelSets ...map[string]string) map[string]string {
	mergedLabels := map[string]string{}
	for _, labels := range labelSets {
		maps.Copy(mergedLabels, labels)
	}
	// Reserved keys are owned by the control plane: drop whatever the Pod carried
	// so Compute rebuilds them from scratch.
	for k := range mergedLabels {
		if mesh_proto.IsReservedLabelKey(k) {
			delete(mergedLabels, k)
		}
	}
	return mergedLabels
}

// computeWorkloadName determines the workload identifier based on a prioritized list of pod labels.
// It iterates through the configured workloadLabels and returns the first non-empty value found.
// If no matching labels exist or the list is empty, it falls back to the ServiceAccount name.
func computeWorkloadName(podLabels map[string]string, workloadLabels []string, serviceAccount string) string {
	for _, labelKey := range workloadLabels {
		if value, ok := podLabels[labelKey]; ok && value != "" {
			return value
		}
	}
	return serviceAccount
}

type ReachableBackendRefs struct {
	Refs []*ReachableBackendRef `json:"refs,omitempty"`
}

type ReachableBackendRef struct {
	Kind   string            `json:"kind,omitempty"`
	Port   *uint32           `json:"port,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
}
