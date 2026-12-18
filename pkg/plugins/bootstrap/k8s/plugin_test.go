package k8s_test

import (
	crypto_tls "crypto/tls"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	runtime_k8s "github.com/kumahq/kuma/v3/pkg/config/plugins/runtime/k8s"
	config_types "github.com/kumahq/kuma/v3/pkg/config/types"
	bootstrap_k8s "github.com/kumahq/kuma/v3/pkg/plugins/bootstrap/k8s"
)

var _ = Describe("admission server TLS options", func() {
	It("leaves the listener to Go defaults when nothing is configured", func() {
		cfg := runtime_k8s.DefaultKubernetesRuntimeConfig().AdmissionServer
		tlsConfig := &crypto_tls.Config{}

		for _, opt := range bootstrap_k8s.AdmissionServerTLSOpts(cfg) {
			opt(tlsConfig)
		}

		Expect(tlsConfig.MinVersion).To(BeZero())
		Expect(tlsConfig.MaxVersion).To(BeZero())
		Expect(tlsConfig.CipherSuites).To(BeNil())
	})

	It("applies the approved suites a strict control plane configures", func() {
		cfg := runtime_k8s.DefaultKubernetesRuntimeConfig().AdmissionServer
		cfg.TlsMinVersion = "TLSv1_2"
		cfg.TlsCipherSuites = config_types.DefaultApprovedCiphers
		tlsConfig := &crypto_tls.Config{}

		for _, opt := range bootstrap_k8s.AdmissionServerTLSOpts(cfg) {
			opt(tlsConfig)
		}

		Expect(tlsConfig.MinVersion).To(Equal(uint16(crypto_tls.VersionTLS12)))
		Expect(tlsConfig.CipherSuites).To(ConsistOf(
			crypto_tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			crypto_tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			crypto_tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			crypto_tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
		))
	})
})
