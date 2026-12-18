package types_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	config_types "github.com/kumahq/kuma/v3/pkg/config/types"
)

var _ = Describe("FedRAMP cipher suites", func() {
	It("resolves the four Go names", func() {
		Expect(config_types.FedRAMPCiphers).To(HaveLen(4))
		for _, cipher := range config_types.FedRAMPCiphers {
			_, err := config_types.TLSCiphers([]string{cipher})
			Expect(err).ToNot(HaveOccurred())
		}
	})

	It("accepts the baseline and the TLS 1.3 names", func() {
		Expect(config_types.ValidateFedRAMPCiphers(config_types.FedRAMPCiphers)).To(Succeed())
		Expect(config_types.ValidateFedRAMPCiphers([]string{"TLS_AES_256_GCM_SHA384"})).To(Succeed())
	})

	It("rejects a suite outside the baseline", func() {
		Expect(config_types.ValidateFedRAMPCiphers([]string{"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256"})).To(HaveOccurred())
		Expect(config_types.ValidateFedRAMPCiphers([]string{"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA"})).To(HaveOccurred())
	})
})
