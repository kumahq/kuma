package v1alpha1

import (
	envoy_cluster "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	envoy_core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_listener "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_tls "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	envoy_resource "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/envoyproxy/go-control-plane/pkg/wellknown"
	"github.com/spiffe/go-spiffe/v2/spiffeid"

	common_tls "github.com/kumahq/kuma/v3/api/common/v1alpha1/tls"
	mesh_proto "github.com/kumahq/kuma/v3/api/mesh/v1alpha1"
	"github.com/kumahq/kuma/v3/pkg/core"
	"github.com/kumahq/kuma/v3/pkg/core/kri"
	core_meta "github.com/kumahq/kuma/v3/pkg/core/metadata"
	"github.com/kumahq/kuma/v3/pkg/core/naming"
	core_plugins "github.com/kumahq/kuma/v3/pkg/core/plugins"
	core_xds "github.com/kumahq/kuma/v3/pkg/core/xds"
	xds_types "github.com/kumahq/kuma/v3/pkg/core/xds/types"
	bldrs_common "github.com/kumahq/kuma/v3/pkg/envoy/builders/common"
	bldrs_core "github.com/kumahq/kuma/v3/pkg/envoy/builders/core"
	bldrs_matcher "github.com/kumahq/kuma/v3/pkg/envoy/builders/matcher"
	bldrs_tls "github.com/kumahq/kuma/v3/pkg/envoy/builders/tls"
	core_rules "github.com/kumahq/kuma/v3/pkg/plugins/policies/core/rules"
	rules_inbound "github.com/kumahq/kuma/v3/pkg/plugins/policies/core/rules/inbound"
	policies_xds "github.com/kumahq/kuma/v3/pkg/plugins/policies/core/xds"
	api "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshtls/api/v1alpha1"
	util_maps "github.com/kumahq/kuma/v3/pkg/util/maps"
	"github.com/kumahq/kuma/v3/pkg/util/pointer"
	"github.com/kumahq/kuma/v3/pkg/util/proto"
	util_slices "github.com/kumahq/kuma/v3/pkg/util/slices"
	xds_context "github.com/kumahq/kuma/v3/pkg/xds/context"
	envoy_common "github.com/kumahq/kuma/v3/pkg/xds/envoy"
	envoy_listeners "github.com/kumahq/kuma/v3/pkg/xds/envoy/listeners"
	xds_tls "github.com/kumahq/kuma/v3/pkg/xds/envoy/tls"
	"github.com/kumahq/kuma/v3/pkg/xds/generator"
	"github.com/kumahq/kuma/v3/pkg/xds/generator/metadata"
	"github.com/kumahq/kuma/v3/pkg/xds/generator/system_names"
)

var logger = core.Log.WithName("MeshTLS")

var _ core_plugins.PolicyPlugin = &plugin{}

type plugin struct{}

func (p plugin) Order() int { return api.MeshTLSResourceTypeDescriptor.Order }

func NewPlugin() core_plugins.Plugin {
	return &plugin{}
}

func (p plugin) Apply(rs *core_xds.ResourceSet, ctx xds_context.Context, proxy *core_xds.Proxy) error {
	if proxy.Dataplane == nil {
		return nil
	}

	log := logger.WithValues(
		"proxyName", proxy.Dataplane.GetMeta().GetName(),
		"mesh", ctx.Mesh.Resource.GetMeta().GetName(),
	)

	if proxy.WorkloadIdentity == nil {
		log.V(1).Info("skip applying MeshTLS, the proxy has no workload identity")
		return nil
	}

	log.V(1).Info("applying")

	policies := proxy.Policies.Dynamic[api.MeshTLSType]

	listeners := policies_xds.GatherListeners(rs)

	if err := applyToInbounds(rs, policies.FromRules, listeners.Inbound, proxy, ctx); err != nil {
		return err
	}
	if err := applyToRealResources(policies, rs, proxy.FedRAMPCiphers); err != nil {
		return err
	}

	return nil
}

func applyToInbounds(
	rs *core_xds.ResourceSet,
	fromRules core_rules.FromRules,
	inboundListeners map[core_rules.InboundListener]*envoy_listener.Listener,
	proxy *core_xds.Proxy,
	ctx xds_context.Context,
) error {
	return policies_xds.ForEachInbound[api.Conf](proxy.Dataplane, fromRules, func(m policies_xds.InboundMatch[api.Conf]) error {
		listener, ok := inboundListeners[m.Listener]
		if !ok {
			return nil
		}

		conf := m.Conf

		if resource, err := configureListener(proxy, ctx, m.Interface, m.Inbound, conf); err != nil {
			return err
		} else if resource != nil {
			rs.Remove(envoy_resource.ListenerType, listener.GetName())
			rs.Add(&core_xds.Resource{
				Name:     resource.GetName(),
				Origin:   metadata.OriginInbound,
				Resource: resource,
			})
		}

		if resource, err := configureInboundPassthroughListener(proxy, conf, false); err != nil {
			return err
		} else if resource != nil {
			rs.Remove(envoy_resource.ListenerType, resource.GetName())
			rs.Add(&core_xds.Resource{
				Name:     resource.GetName(),
				Origin:   metadata.OriginTransparent,
				Resource: resource,
			})
		}

		if resource, err := configureInboundPassthroughListener(proxy, conf, true); err != nil {
			return err
		} else if resource != nil {
			rs.Remove(envoy_resource.ListenerType, resource.GetName())
			rs.Add(&core_xds.Resource{
				Name:     resource.GetName(),
				Origin:   metadata.OriginTransparent,
				Resource: resource,
			})
		}

		return nil
	})
}

func applyToRealResources(
	policies core_xds.TypedMatchingPolicies,
	rs *core_xds.ResourceSet,
	fedramp bool,
) error {
	conf, err := allIncomingTrafficConf(policies)
	if err != nil {
		return err
	}

	return policies_xds.ForEachOrigin(rs, func(_ kri.Identifier, resType core_xds.ResourcesByType) error {
		for _, cluster := range resType[envoy_resource.ClusterType] {
			if err := configureTLSParams(conf, cluster.Resource.(*envoy_cluster.Cluster), fedramp); err != nil {
				return err
			}
		}

		return nil
	}, core_xds.NonMeshExternalService)
}

// allIncomingTrafficConf returns the conf that covers every connection, which
// is what the upstream side of a cluster needs: the policy is always
// `Mesh/Mesh` here, so any inbound rule carries it.
//
// A proxy with no inbounds, a delegated gateway being the case that matters,
// has no inbound rules at all. Falling back to the policies matched for the
// whole proxy keeps its clusters configured, instead of leaving them on
// Envoy's client defaults while the backends they dial are pinned higher.
func allIncomingTrafficConf(policies core_xds.TypedMatchingPolicies) (api.Conf, error) {
	for _, rules := range policies.FromRules.InboundRules {
		return rules_inbound.MatchesAllIncomingTraffic[api.Conf](rules), nil
	}

	matched := &api.MeshTLSResourceList{}
	for _, policy := range policies.DataplanePolicies {
		if err := matched.AddItem(policy); err != nil {
			return api.Conf{}, err
		}
	}

	rules, err := rules_inbound.BuildRules(matched)
	if err != nil {
		return api.Conf{}, err
	}

	return rules_inbound.MatchesAllIncomingTraffic[api.Conf](rules), nil
}

// meshCiphers returns the cipher suites for a mesh mTLS context: the policy's
// tlsCiphers when set, and the FedRAMP baseline list otherwise, but only on a
// control plane in the strict FedRAMP mode. A policy that names a suite outside
// the baseline, which only a lax control plane could have accepted, keeps its
// FedRAMP suites and falls back to the baseline when it names none. Any other
// control plane leaves the suites to Envoy.
func meshCiphers(conf api.Conf, fedramp bool) []common_tls.TlsCipher {
	ciphers := pointer.Deref(conf.TlsCiphers)
	if !fedramp {
		return ciphers
	}
	allowed := make(map[common_tls.TlsCipher]struct{}, len(common_tls.FedRAMPCiphers))
	for _, cipher := range common_tls.FedRAMPCiphers {
		allowed[cipher] = struct{}{}
	}
	var kept []common_tls.TlsCipher
	for _, cipher := range ciphers {
		if _, ok := allowed[cipher]; ok {
			kept = append(kept, cipher)
		}
	}
	if len(kept) == 0 {
		return common_tls.FedRAMPCiphers
	}
	return kept
}

// meshMinVersion returns the minimum version for a mesh mTLS context: the
// policy's minimum when set, and otherwise the policy's maximum when that is
// below TLS 1.2, so a max-only policy keeps a valid range. Otherwise it returns
// nil and Envoy's floor of TLS 1.2 applies. Kuma leaves the floor alone rather
// than raising it to TLS 1.3, because a peer that has not restarted on this
// version yet still caps itself at TLS 1.2. TLS 1.3 is still what two default
// peers negotiate, since the outbound maximum is TLS 1.3. In the strict FedRAMP
// mode a floor below TLS 1.2 is raised, since the baseline suites start there.
func meshMinVersion(conf api.Conf, fedramp bool) *common_tls.TlsVersion {
	version := pointer.Deref(conf.TlsVersion)
	minVersion := func() *common_tls.TlsVersion {
		if version.Min != nil && *version.Min != common_tls.TLSVersionAuto {
			return version.Min
		}
		if version.Max != nil && *version.Max != common_tls.TLSVersionAuto &&
			common_tls.TlsVersionOrder[*version.Max] < common_tls.TlsVersionOrder[common_tls.TLSVersion12] {
			return version.Max
		}
		return nil
	}()
	if fedramp && minVersion != nil &&
		common_tls.TlsVersionOrder[*minVersion] < common_tls.TlsVersionOrder[common_tls.TLSVersion12] {
		return pointer.To(common_tls.TLSVersion12)
	}
	return minVersion
}

// meshMaxVersion returns the maximum version for a mesh mTLS context. In the
// strict FedRAMP mode a maximum below TLS 1.2 is raised to it, so the context
// can still offer a suite the baseline has.
func meshMaxVersion(conf api.Conf, fedramp bool) *common_tls.TlsVersion {
	version := pointer.Deref(conf.TlsVersion)
	if fedramp && version.Max != nil && *version.Max != common_tls.TLSVersionAuto &&
		common_tls.TlsVersionOrder[*version.Max] < common_tls.TlsVersionOrder[common_tls.TLSVersion12] {
		return pointer.To(common_tls.TLSVersion12)
	}
	return version.Max
}

func configureTLSParams(conf api.Conf, cluster *envoy_cluster.Cluster, fedramp bool) error {
	if cluster.TransportSocket.GetName() != wellknown.TransportSocketTLS {
		// we only want to configure TLS Version on listeners protected by Kuma's TLS
		return nil
	}

	var dst envoy_tls.UpstreamTlsContext
	if err := proto.UnmarshalAnyTo(cluster.TransportSocket.GetTypedConfig(), &dst); err != nil {
		return err
	}

	minVersion := meshMinVersion(conf, fedramp)
	maxVersion := meshMaxVersion(conf, fedramp)
	ciphers := meshCiphers(conf, fedramp)

	if dst.CommonTlsContext.TlsParams == nil {
		dst.CommonTlsContext.TlsParams = &envoy_tls.TlsParameters{}
	}

	if len(ciphers) > 0 {
		dst.CommonTlsContext.TlsParams.CipherSuites = util_slices.Map(ciphers, common_tls.TlsCipher.String)
	} else {
		// leave Envoy's defaults, a policy that negotiates below TLS 1.2 asks
		// for suites the FedRAMP list does not have
		dst.CommonTlsContext.TlsParams.CipherSuites = nil
	}

	if minVersion != nil {
		dst.CommonTlsContext.TlsParams.TlsMinimumProtocolVersion = common_tls.ToTlsVersion(minVersion)
	}

	dst.CommonTlsContext.TlsParams.TlsMaximumProtocolVersion = common_tls.ToUpstreamMaxTlsVersion(maxVersion)

	logger.V(1).Info("computed outbound tls params", "params", dst.CommonTlsContext.TlsParams)

	pbst, err := proto.MarshalAnyDeterministic(&dst)
	if err != nil {
		return err
	}

	cluster.TransportSocket = &envoy_core.TransportSocket{
		Name: "envoy.transport_sockets.tls",
		ConfigType: &envoy_core.TransportSocket_TypedConfig{
			TypedConfig: pbst,
		},
	}

	return nil
}

func configureInboundPassthroughListener(
	proxy *core_xds.Proxy,
	conf api.Conf,
	ipv6 bool,
) (envoy_common.NamedResource, error) {
	// mirror the conditions under which TransparentProxyGenerator emits the
	// passthrough listener, otherwise we replace a listener that doesn't exist
	// and point it at a cluster that was never generated
	tpCfg := proxy.GetTransparentProxy()
	if tpCfg == nil || !tpCfg.Redirect.Outbound.Enabled || proxy.Metadata.HasFeature(xds_types.FeatureBindOutbounds) {
		return nil, nil
	}
	if ipv6 && !tpCfg.EnabledIPv6() {
		return nil, nil
	}
	tlsMode := getMeshTLSMode(conf.Mode)
	address := metadata.TransparentAllIPv4
	inboundName := naming.ContextualTransparentProxyName("inbound", 4)
	if ipv6 {
		inboundName = naming.ContextualTransparentProxyName("inbound", 6)
		address = metadata.TransparentAllIPv6
	}
	statPrefix := inboundName
	switch tlsMode {
	case api.ModeStrict, api.ModePermissive:
		return generator.CreateInboundPassthroughListener(
			proxy,
			inboundName,
			address,
			tpCfg.Redirect.Inbound.Port.Uint32(),
			tlsMode == api.ModeStrict,
			statPrefix,
		)
	}
	return nil, nil
}

func configureListener(
	proxy *core_xds.Proxy,
	xdsCtx xds_context.Context,
	iface mesh_proto.InboundInterface,
	inbound *mesh_proto.Dataplane_Networking_Inbound,
	conf api.Conf,
) (envoy_common.NamedResource, error) {
	inboundContextualID := naming.MustContextualInboundName(proxy.Dataplane, iface.InboundName)

	listener := envoy_listeners.NewListenerBuilder(proxy.APIVersion, inboundContextualID).
		Configure(envoy_listeners.InboundListener(iface.DataplaneIP, iface.DataplanePort, core_xds.SocketAddressProtocolTCP)).
		Configure(envoy_listeners.StatPrefix(inboundContextualID)).
		Configure(envoy_listeners.TransparentProxying(proxy)).
		Configure(envoy_listeners.TagsMetadata(generator.InboundListenerTags(proxy.Dataplane, inboundContextualID)))

	downstreamCtx, err := downstreamTLSContext(xdsCtx, proxy, conf)
	if err != nil {
		return nil, err
	}

	protocol := core_meta.ParseProtocol(inbound.GetProtocol())

	filterChainKumaTLS := generator.FilterChainBuilder(protocol, proxy, iface).
		Configure(envoy_listeners.DownstreamTlsContext(downstreamCtx))

	if getMeshTLSMode(conf.Mode) == api.ModeStrict {
		return listener.Configure(envoy_listeners.FilterChain(filterChainKumaTLS)).Build()
	}

	filterChainRawBuffer := generator.FilterChainBuilder(protocol, proxy, iface).
		Configure(envoy_listeners.MatchTransportProtocol(core_meta.ProtocolRawBuffer))

	// we need to differentiate between just TLS and Kuma's TLS, because with permissive mode the app
	// itself might be protected by TLS
	filterChainTLS := generator.FilterChainBuilder(protocol, proxy, iface).
		Configure(envoy_listeners.MatchTransportProtocol(core_meta.ProtocolTLS))

	filterChainKumaTLS.
		Configure(envoy_listeners.MatchTransportProtocol(core_meta.ProtocolTLS)).
		Configure(envoy_listeners.MatchApplicationProtocols(xds_tls.KumaALPNProtocols...))

	return listener.
		Configure(envoy_listeners.TLSInspector()).
		Configure(envoy_listeners.FilterChain(filterChainRawBuffer)).
		Configure(envoy_listeners.FilterChain(filterChainTLS)).
		Configure(envoy_listeners.FilterChain(filterChainKumaTLS)).
		Build()
}

func downstreamTLSContext(xdsCtx xds_context.Context, proxy *core_xds.Proxy, conf api.Conf) (*envoy_tls.DownstreamTlsContext, error) {
	if proxy.WorkloadIdentity == nil {
		return nil, nil
	}

	var sanMatchers []*bldrs_common.Builder[envoy_tls.SubjectAltNameMatcher]
	// Spire delivers SANs validator and we don't support MeshTrust with spire
	// TODO: do we need this validator since we have a better validator of CA matched with TrustDomain
	// check: pkg/core/resources/apis/meshtrust/generator/v1alpha1/secrets.go
	if proxy.WorkloadIdentity.ManagementMode == core_xds.KumaManagementMode {
		for _, trustDomain := range util_maps.SortedKeys(xdsCtx.Mesh.CAsByTrustDomain) {
			id, err := spiffeid.TrustDomainFromString(trustDomain)
			if err != nil {
				return nil, err
			}
			conf := bldrs_tls.NewSubjectAltNameMatcher().Configure(bldrs_tls.URI(bldrs_matcher.NewStringMatcher().Configure(bldrs_matcher.PrefixMatcher(id.IDString() + "/"))))
			sanMatchers = append(sanMatchers, conf)
		}
	}

	validationCtx := func() bldrs_common.Configurer[envoy_tls.SdsSecretConfig] {
		return bldrs_tls.SdsSecretConfigSource(
			system_names.SystemResourceNameCABundle,
			bldrs_core.NewConfigSource().Configure(bldrs_core.Sds()),
		)
	}
	if proxy.WorkloadIdentity.ExternalValidationSourceConfigurer != nil {
		validationCtx = func() bldrs_common.Configurer[envoy_tls.SdsSecretConfig] {
			return proxy.WorkloadIdentity.ExternalValidationSourceConfigurer()
		}
	}

	minVersion := meshMinVersion(conf, proxy.FedRAMPCiphers)
	maxVersion := meshMaxVersion(conf, proxy.FedRAMPCiphers)
	ciphers := meshCiphers(conf, proxy.FedRAMPCiphers)

	return bldrs_tls.NewDownstreamTLSContext().
		Configure(
			bldrs_tls.DownstreamCommonTlsContext(
				bldrs_tls.NewCommonTlsContext().
					Configure(bldrs_common.If(len(ciphers) > 0, bldrs_tls.CipherSuites(ciphers))).
					Configure(bldrs_common.If(minVersion != nil, bldrs_tls.TlsMinVersion(minVersion))).
					Configure(bldrs_common.If(maxVersion != nil, bldrs_tls.TlsMaxVersion(maxVersion))).
					Configure(
						bldrs_tls.CombinedCertificateValidationContext(
							bldrs_tls.NewCombinedCertificateValidationContext().
								Configure(
									bldrs_tls.DefaultValidationContext(
										bldrs_tls.NewDefaultValidationContext().
											Configure(bldrs_tls.SANs(sanMatchers)),
									),
								).
								Configure(
									bldrs_tls.ValidationContextSdsSecretConfig(
										bldrs_tls.NewTlsCertificateSdsSecretConfigs().Configure(validationCtx()),
									),
								),
						),
					).
					Configure(
						bldrs_tls.TlsCertificateSdsSecretConfigs([]*bldrs_common.Builder[envoy_tls.SdsSecretConfig]{
							bldrs_tls.NewTlsCertificateSdsSecretConfigs().Configure(
								proxy.WorkloadIdentity.IdentitySourceConfigurer(),
							),
						}),
					),
			),
		).
		Configure(bldrs_tls.RequireClientCertificate(true)).
		Build()
}

// getMeshTLSMode resolves the TLS mode of an inbound. Only a MeshTLS policy can
// select Permissive, everything else defaults to Strict.
func getMeshTLSMode(confMode *api.Mode) api.Mode {
	if confMode != nil {
		return *confMode
	}
	return api.ModeStrict
}
