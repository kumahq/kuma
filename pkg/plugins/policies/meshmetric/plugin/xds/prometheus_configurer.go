package xds

import (
	envoy_listener "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"

	common_tls "github.com/kumahq/kuma/v3/api/common/v1alpha1/tls"
	"github.com/kumahq/kuma/v3/pkg/core"
	core_xds "github.com/kumahq/kuma/v3/pkg/core/xds"
	api "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshmetric/api/v1alpha1"
	util_slices "github.com/kumahq/kuma/v3/pkg/util/slices"
	envoy_common "github.com/kumahq/kuma/v3/pkg/xds/envoy"
	envoy_clusters "github.com/kumahq/kuma/v3/pkg/xds/envoy/clusters"
	envoy_listeners "github.com/kumahq/kuma/v3/pkg/xds/envoy/listeners"
	"github.com/kumahq/kuma/v3/pkg/xds/generator"
)

var log = core.Log.WithName("MeshMetric")

type PrometheusConfigurer struct {
	Backend         *api.PrometheusBackend
	ClusterName     string
	ListenerName    string
	StatPrefix      string
	EndpointAddress string
	StatsPath       string
	IPv6Enabled     bool
}

func (pc *PrometheusConfigurer) ConfigureCluster(proxy *core_xds.Proxy) (envoy_common.NamedResource, error) {
	return envoy_clusters.NewClusterBuilder(proxy.APIVersion, pc.ClusterName).
		Configure(envoy_clusters.ProvidedEndpointCluster(proxy.Dataplane.IsIPv6(),
			core_xds.Endpoint{
				UnixDomainPath: core_xds.MetricsHijackerSocketName(proxy.Metadata.WorkDir, proxy.Id.ToResourceKey().Name, proxy.Id.ToResourceKey().Mesh),
			},
		)).
		Configure(envoy_clusters.DefaultTimeout()).
		Build()
}

func (pc *PrometheusConfigurer) ConfigureListener(proxy *core_xds.Proxy) (envoy_common.NamedResource, error) {
	if pc.Backend.Tls != nil && pc.Backend.Tls.Mode == api.ActiveMTLSBackend {
		return pc.activeMTLSBackendListener(proxy)
	}

	var listener envoy_common.NamedResource
	var err error

	if pc.useProvidedTls(proxy.Metadata) {
		listener, err = pc.providedTlsListener(proxy)
		if err != nil {
			return nil, err
		}
	} else {
		listener, err = pc.unsecuredListener(proxy)
		if err != nil {
			return nil, err
		}
	}

	return listener, nil
}

func (pc *PrometheusConfigurer) useProvidedTls(metadata *core_xds.DataplaneMetadata) bool {
	return pc.Backend.Tls != nil && pc.Backend.Tls.Mode == api.ProvidedTLS && certsConfigured(metadata)
}

func certsConfigured(metadata *core_xds.DataplaneMetadata) bool {
	if metadata.MetricsCertPath == "" || metadata.MetricsKeyPath == "" {
		log.Info("cannot configure TLS for prometheus listener because paths to the certificate and the key wasn't provided, fallback to not secured endpoint")
		return false
	}
	return true
}

func (pc *PrometheusConfigurer) providedTlsListener(proxy *core_xds.Proxy) (envoy_common.NamedResource, error) {
	match := envoy_listeners.MatchTransportProtocol("tls")
	return pc.baseSecuredListenerBuilder(proxy, match).
		Configure(envoy_listeners.FilterChain(
			envoy_listeners.NewFilterChainBuilder(proxy.APIVersion, envoy_common.AnonymousResource).Configure(
				envoy_listeners.ServerSideStaticTLS(core_xds.ServerSideTLSCertPaths{
					CertPath: proxy.Metadata.MetricsCertPath,
					KeyPath:  proxy.Metadata.MetricsKeyPath,
				}, providedTlsCipherSuites(proxy)),
				envoy_listeners.StaticEndpoints(pc.IPv6Enabled, pc.ListenerName, pc.staticEndpoint()),
			),
		)).
		Build()
}

// activeMTLSBackendListener requires a client certificate that the mesh trusts, except for
// scrapes from the dataplane address or from a loopback address. Without a workload identity
// only these local scrapes work.
func (pc *PrometheusConfigurer) activeMTLSBackendListener(proxy *core_xds.Proxy) (envoy_common.NamedResource, error) {
	listener := pc.baseSecuredListenerBuilder(proxy, envoy_listeners.MatchSourceType(envoy_listener.FilterChainMatch_SAME_IP_OR_LOOPBACK))

	downstreamTLS, err := generator.MeshIdentityDownstreamTLS(proxy)
	if err != nil {
		return nil, err
	}
	if downstreamTLS == nil {
		log.V(1).Info("ActiveMTLSBackend listener accepts only scrapes from the dataplane address or from a loopback address because the dataplane has no workload identity", "dataplane", proxy.Id.String())
		return listener.Build()
	}

	return listener.
		Configure(envoy_listeners.FilterChain(
			envoy_listeners.NewFilterChainBuilder(proxy.APIVersion, envoy_common.AnonymousResource).Configure(
				envoy_listeners.DownstreamTlsContext(downstreamTLS),
				envoy_listeners.StaticEndpoints(pc.IPv6Enabled, pc.ListenerName, pc.staticEndpoint()),
			),
		)).
		Build()
}

func (pc *PrometheusConfigurer) unsecuredListener(proxy *core_xds.Proxy) (envoy_common.NamedResource, error) {
	return envoy_listeners.NewInboundListenerBuilder(proxy.APIVersion, pc.EndpointAddress, pc.Backend.Port, core_xds.SocketAddressProtocolTCP).
		WithOverwriteName(pc.ListenerName).
		Configure(envoy_listeners.StatPrefix(pc.StatPrefix)).
		Configure(envoy_listeners.FilterChain(envoy_listeners.NewFilterChainBuilder(proxy.APIVersion, envoy_common.AnonymousResource).
			Configure(envoy_listeners.StaticEndpoints(pc.IPv6Enabled, pc.ListenerName, pc.staticEndpoint())),
		)).
		Build()
}

func (pc *PrometheusConfigurer) baseSecuredListenerBuilder(proxy *core_xds.Proxy, match envoy_listeners.FilterChainBuilderOpt) *envoy_listeners.ListenerBuilder {
	return envoy_listeners.NewInboundListenerBuilder(proxy.APIVersion, pc.EndpointAddress, pc.Backend.Port, core_xds.SocketAddressProtocolTCP).
		WithOverwriteName(pc.ListenerName).
		Configure(envoy_listeners.StatPrefix(pc.StatPrefix)).
		// generate filter chain that does not require mTLS when DP scrapes itself (for example DP next to Prometheus Server)
		Configure(envoy_listeners.FilterChain(
			envoy_listeners.NewFilterChainBuilder(proxy.APIVersion, envoy_common.AnonymousResource).Configure(
				match,
				envoy_listeners.StaticEndpoints(pc.IPv6Enabled, pc.ListenerName, pc.staticEndpoint())),
		))
}

func (pc *PrometheusConfigurer) staticEndpoint() []*envoy_common.StaticEndpointPath {
	return []*envoy_common.StaticEndpointPath{
		{
			ClusterName: pc.ClusterName,
			Path:        pc.Backend.Path,
			RewritePath: pc.StatsPath,
		},
	}
}

// providedTlsCipherSuites pins the FedRAMP list on the provided-certificate
// listener only on a strict control plane; everywhere else Envoy's defaults
// apply.
func providedTlsCipherSuites(proxy *core_xds.Proxy) []string {
	if !proxy.FedRAMPCiphers {
		return nil
	}
	return util_slices.Map(common_tls.FedRAMPCiphers, common_tls.TlsCipher.String)
}
