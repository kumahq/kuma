package types_test

import (
	"crypto/tls"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	config_types "github.com/kumahq/kuma/v3/pkg/config/types"
)

var _ = Describe("FedRAMPCiphers", func() {
	It("resolves to the four ECDHE AES-GCM suites", func() {
		ids, err := config_types.TLSCiphers(config_types.FedRAMPCiphers)
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(ConsistOf(
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
		))
	})
})
