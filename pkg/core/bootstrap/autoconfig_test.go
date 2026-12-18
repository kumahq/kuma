package bootstrap

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	kuma_cp "github.com/kumahq/kuma/v3/pkg/config/app/kuma-cp"
	config_types "github.com/kumahq/kuma/v3/pkg/config/types"
)

var _ = Describe("Auto configuration", func() {
	It("should autoconfigure xds params", func() {
		// given
		cfg := kuma_cp.DefaultConfig()
		cfg.DpServer.Port = 1234
		cfg.General.WorkDir = "./kuma"
		// when
		err := autoconfigure(&cfg)

		// then
		Expect(err).ToNot(HaveOccurred())

		// and
		Expect(cfg.BootstrapServer.Params.XdsPort).To(Equal(uint32(1234)))
	})

	It("should leave the server cipher lists to Envoy and Go when the mode is off", func() {
		// given
		cfg := kuma_cp.DefaultConfig()

		// when
		err := autoconfigure(&cfg)

		// then
		Expect(err).ToNot(HaveOccurred())
		Expect(cfg.ApiServer.HTTPS.TlsCipherSuites).To(BeEmpty())
		Expect(cfg.DpServer.TlsCipherSuites).To(BeEmpty())
		Expect(cfg.MonitoringAssignmentServer.TlsCipherSuites).To(BeEmpty())
		Expect(cfg.Multizone.Global.KDS.TlsCipherSuites).To(BeEmpty())
		Expect(cfg.InterCp.Server.TlsCipherSuites).To(BeEmpty())
		Expect(cfg.Diagnostics.TlsCipherSuites).To(BeEmpty())
	})

	It("should default every server to the approved suites in the strict mode", func() {
		// given
		cfg := kuma_cp.DefaultConfig()
		cfg.General.TlsCipherMode = kuma_cp.TlsCipherModeStrict

		// when
		err := autoconfigure(&cfg)

		// then
		Expect(err).ToNot(HaveOccurred())
		Expect(cfg.ApiServer.HTTPS.TlsCipherSuites).To(Equal(config_types.DefaultApprovedCiphers))
		Expect(cfg.DpServer.TlsCipherSuites).To(Equal(config_types.DefaultApprovedCiphers))
		Expect(cfg.MonitoringAssignmentServer.TlsCipherSuites).To(Equal(config_types.DefaultApprovedCiphers))
		Expect(cfg.Multizone.Global.KDS.TlsCipherSuites).To(Equal(config_types.DefaultApprovedCiphers))
		Expect(cfg.InterCp.Server.TlsCipherSuites).To(Equal(config_types.DefaultApprovedCiphers))
		Expect(cfg.Diagnostics.TlsCipherSuites).To(Equal(config_types.DefaultApprovedCiphers))
	})

	It("should default the servers to the approved list an operator configures", func() {
		// given
		cfg := kuma_cp.DefaultConfig()
		cfg.General.TlsCipherMode = kuma_cp.TlsCipherModeStrict
		cfg.General.TlsApprovedCipherSuites = []string{"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256"}

		// when
		err := autoconfigure(&cfg)

		// then
		Expect(err).ToNot(HaveOccurred())
		Expect(cfg.ApiServer.HTTPS.TlsCipherSuites).To(Equal([]string{"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256"}))
		Expect(cfg.DpServer.TlsCipherSuites).To(Equal([]string{"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256"}))
	})

	It("should accept a suite the operator added to the approved list", func() {
		// given
		cfg := kuma_cp.DefaultConfig()
		cfg.General.TlsCipherMode = kuma_cp.TlsCipherModeStrict
		cfg.General.TlsApprovedCipherSuites = append(cfg.General.TlsApprovedCipherSuites, "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA")

		// when a server names it explicitly
		cfg.DpServer.TlsCipherSuites = []string{"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA"}
		err := autoconfigure(&cfg)

		// then
		Expect(err).ToNot(HaveOccurred())
		Expect(cfg.DpServer.TlsCipherSuites).To(Equal([]string{"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA"}))
	})

	It("should keep a approved list a server already names", func() {
		// given
		cfg := kuma_cp.DefaultConfig()
		cfg.General.TlsCipherMode = kuma_cp.TlsCipherModeStrict
		cfg.DpServer.TlsCipherSuites = []string{"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256"}

		// when
		err := autoconfigure(&cfg)

		// then
		Expect(err).ToNot(HaveOccurred())
		Expect(cfg.DpServer.TlsCipherSuites).To(Equal([]string{"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256"}))
	})

	It("should refuse a cipher suite outside the approved list in the strict mode", func() {
		// given
		cfg := kuma_cp.DefaultConfig()
		cfg.General.TlsCipherMode = kuma_cp.TlsCipherModeStrict
		cfg.General.TlsCipherSuites = []string{"TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256"}

		// when
		err := autoconfigure(&cfg)

		// then
		Expect(err).To(MatchError(ContainSubstring("general.tlsCipherSuites")))
		Expect(err).To(MatchError(ContainSubstring("TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256")))
	})

	It("should refuse a per-server suite outside the approved list in the strict mode", func() {
		// given
		cfg := kuma_cp.DefaultConfig()
		cfg.General.TlsCipherMode = kuma_cp.TlsCipherModeStrict
		cfg.ApiServer.HTTPS.TlsCipherSuites = []string{"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA"}

		// when
		err := autoconfigure(&cfg)

		// then
		Expect(err).To(MatchError(ContainSubstring("apiServer.https.tlsCipherSuites")))
	})

	It("should fill intercp instance address", func() {
		// given
		cfg := kuma_cp.DefaultConfig()

		// when
		err := autoconfigure(&cfg)

		// then
		Expect(err).ToNot(HaveOccurred())
		Expect(cfg.InterCp.Catalog.InstanceAddress).ToNot(BeEmpty())
	})
})
