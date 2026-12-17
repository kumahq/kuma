package types_test

import (
	"crypto/tls"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	config_types "github.com/kumahq/kuma/v3/pkg/config/types"
)

var _ = Describe("ValidateTLSVersionRange", func() {
	DescribeTable("checks the range",
		func(minVersion, maxVersion string, wantErr bool) {
			err := config_types.ValidateTLSVersionRange(minVersion, maxVersion)
			if wantErr {
				Expect(err).To(HaveOccurred())
				return
			}
			Expect(err).ToNot(HaveOccurred())
		},
		Entry("both unset", "", "", false),
		Entry("only a maximum", "", "TLSv1_2", false),
		Entry("only a minimum", "TLSv1_3", "", false),
		Entry("ordered range", "TLSv1_2", "TLSv1_3", false),
		Entry("equal bounds", "TLSv1_2", "TLSv1_2", false),
		Entry("reversed range", "TLSv1_3", "TLSv1_2", true),
		Entry("unsupported value", "TLSv1_4", "TLSv1_2", false),
	)
})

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
