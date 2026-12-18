package v3_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	core_xds "github.com/kumahq/kuma/v3/pkg/core/xds"
	plugins_xds "github.com/kumahq/kuma/v3/pkg/plugins/policies/core/xds"
	util_proto "github.com/kumahq/kuma/v3/pkg/util/proto"
	envoy_common "github.com/kumahq/kuma/v3/pkg/xds/envoy"
	. "github.com/kumahq/kuma/v3/pkg/xds/envoy/listeners"
)

var _ = Describe("ServerSideStaticTLS", func() {
	It("should generate proper Envoy config", func() {
		// given
		certs := core_xds.ServerSideTLSCertPaths{
			CertPath: "/tmp/cert.pem",
			KeyPath:  "/tmp/key.pem",
		}

		cluster := plugins_xds.NewClusterBuilder().WithService("localhost:8080").Build()

		// when
		listener, err := NewInboundListenerBuilder(envoy_common.APIV3, "192.168.0.1", 8080, core_xds.SocketAddressProtocolTCP).
			Configure(FilterChain(NewFilterChainBuilder(envoy_common.APIV3, "").
				Configure(ServerSideStaticTLS(certs, nil)).
				Configure(TcpProxyDeprecated("localhost:8080", cluster)))).
			Build()

		// then
		Expect(err).ToNot(HaveOccurred())
		actual, err := util_proto.ToYAML(listener)
		Expect(err).ToNot(HaveOccurred())
		Expect(actual).To(MatchYAML(`
            address:
              socketAddress:
                address: 192.168.0.1
                portValue: 8080
            filterChains:
            - filters:
              - name: envoy.filters.network.tcp_proxy
                typedConfig:
                  '@type': type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy
                  cluster: localhost:8080
                  statPrefix: localhost_8080
              transportSocket:
                name: envoy.transport_sockets.tls
                typedConfig:
                  '@type': type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext
                  commonTlsContext:
                    tlsCertificates:
                    - certificateChain:
                        filename: "/tmp/cert.pem"
                      privateKey:
                        filename: "/tmp/key.pem"
            name: inbound:192.168.0.1:8080
            trafficDirection: INBOUND
            enableReusePort: true`))
	})

	It("should pin the cipher suites when the caller passes them", func() {
		// given
		certs := core_xds.ServerSideTLSCertPaths{
			CertPath: "/tmp/cert.pem",
			KeyPath:  "/tmp/key.pem",
		}

		cluster := plugins_xds.NewClusterBuilder().WithService("localhost:8080").Build()

		// when
		listener, err := NewInboundListenerBuilder(envoy_common.APIV3, "192.168.0.1", 8080, core_xds.SocketAddressProtocolTCP).
			Configure(FilterChain(NewFilterChainBuilder(envoy_common.APIV3, "").
				Configure(ServerSideStaticTLS(certs, []string{
					"ECDHE-ECDSA-AES128-GCM-SHA256",
					"ECDHE-RSA-AES128-GCM-SHA256",
				})).
				Configure(TcpProxyDeprecated("localhost:8080", cluster)))).
			Build()

		// then
		Expect(err).ToNot(HaveOccurred())
		actual, err := util_proto.ToYAML(listener)
		Expect(err).ToNot(HaveOccurred())
		Expect(actual).To(MatchYAML(`
            address:
              socketAddress:
                address: 192.168.0.1
                portValue: 8080
            filterChains:
            - filters:
              - name: envoy.filters.network.tcp_proxy
                typedConfig:
                  '@type': type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy
                  cluster: localhost:8080
                  statPrefix: localhost_8080
              transportSocket:
                name: envoy.transport_sockets.tls
                typedConfig:
                  '@type': type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext
                  commonTlsContext:
                    tlsCertificates:
                    - certificateChain:
                        filename: "/tmp/cert.pem"
                      privateKey:
                        filename: "/tmp/key.pem"
                    tlsParams:
                      cipherSuites:
                      - ECDHE-ECDSA-AES128-GCM-SHA256
                      - ECDHE-RSA-AES128-GCM-SHA256
            name: inbound:192.168.0.1:8080
            trafficDirection: INBOUND
            enableReusePort: true`))
	})
})
