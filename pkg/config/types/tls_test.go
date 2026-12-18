package types_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	common_tls "github.com/kumahq/kuma/v3/api/common/v1alpha1/tls"
	config_types "github.com/kumahq/kuma/v3/pkg/config/types"
)

var _ = Describe("approved cipher suites", func() {
	It("resolves the approved list to the names Envoy selects", func() {
		envoyCiphers, err := config_types.ToEnvoyCiphers(config_types.DefaultApprovedCiphers)
		Expect(err).ToNot(HaveOccurred())
		Expect(envoyCiphers).To(Equal([]common_tls.TlsCipher{
			common_tls.EcdheEcdsaAes128GcmSha256,
			common_tls.EcdheRsaAes128GcmSha256,
			common_tls.EcdheEcdsaAes256GcmSha384,
			common_tls.EcdheRsaAes256GcmSha384,
		}))
	})

	It("resolves a suite outside the baseline, so an operator adds one in config", func() {
		envoyCiphers, err := config_types.ToEnvoyCiphers([]string{"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA"})
		Expect(err).ToNot(HaveOccurred())
		Expect(envoyCiphers).To(Equal([]common_tls.TlsCipher{common_tls.TlsCipher("ECDHE-RSA-AES128-SHA")}))
	})

	It("rejects a TLS 1.3 suite and an unknown name", func() {
		_, err := config_types.ToEnvoyCiphers([]string{"TLS_AES_256_GCM_SHA384"})
		Expect(err).To(HaveOccurred())

		_, err = config_types.ToEnvoyCiphers([]string{"TLS_NOT_A_SUITE"})
		Expect(err).To(HaveOccurred())
	})

	It("rejects a server list outside the approved one, but leaves TLS 1.3 names alone", func() {
		Expect(config_types.ValidateAgainstApproved(config_types.DefaultApprovedCiphers, config_types.DefaultApprovedCiphers)).To(Succeed())
		Expect(config_types.ValidateAgainstApproved([]string{"TLS_AES_256_GCM_SHA384"}, config_types.DefaultApprovedCiphers)).To(Succeed())
		Expect(config_types.ValidateAgainstApproved([]string{"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256"}, config_types.DefaultApprovedCiphers)).To(HaveOccurred())
		Expect(config_types.ValidateAgainstApproved([]string{"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA"}, config_types.DefaultApprovedCiphers)).To(HaveOccurred())
	})
})
