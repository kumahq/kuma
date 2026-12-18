package v1alpha1_test

import (
	"os"
	"path"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"sigs.k8s.io/yaml"

	common_tls "github.com/kumahq/kuma/v3/api/common/v1alpha1/tls"
	core_model "github.com/kumahq/kuma/v3/pkg/core/resources/model"
	"github.com/kumahq/kuma/v3/pkg/plugins/policies/meshtls/api/v1alpha1"
	"github.com/kumahq/kuma/v3/pkg/test/matchers"
	test_model "github.com/kumahq/kuma/v3/pkg/test/resources/model"
)

var _ = Describe("MeshTLS", func() {
	Describe("Validate()", func() {
		type testCase struct {
			name string
			file string
		}

		DescribeTable("should validate all fields and return as much individual errors as possible",
			func(given testCase) {
				// setup
				meshTLS := v1alpha1.NewMeshTLSResource()

				// when
				contents, err := os.ReadFile(path.Join("testdata", given.file+".input.yaml"))
				Expect(err).ToNot(HaveOccurred())
				err = core_model.FromYAML(contents, &meshTLS.Spec)
				Expect(err).ToNot(HaveOccurred())

				meshTLS.SetMeta(&test_model.ResourceMeta{
					Name: given.name,
					Mesh: core_model.DefaultMesh,
				})
				// and
				verr := meshTLS.Validate()
				actual, err := yaml.Marshal(verr)
				// have to do this otherwise valid cases will have null in the contents
				if string(actual) == "null\n" {
					actual = []byte{}
				}
				Expect(err).ToNot(HaveOccurred())

				// then
				Expect(actual).To(matchers.MatchGoldenYAML(path.Join("testdata", given.file+".output.yaml")))
			},
			Entry("full passing example", testCase{
				name: "meshtls-1",
				file: "full-valid",
			}),
			Entry("full failing example", testCase{
				name: "meshtls-2",
				file: "full-invalid",
			}),
			Entry("invalid top level", testCase{
				name: "meshtls-3",
				file: "invalid-top-level",
			}),
			Entry("full passing without top level", testCase{
				name: "meshtls-4",
				file: "full-valid-no-top-target",
			}),
			Entry("sectionName without from or rules", testCase{
				name: "meshtls-5",
				file: "invalid-top-level-sectionName",
			}),
			Entry("invalid top level kind dataplane", testCase{
				name: "meshtls-6",
				file: "invalid-top-level-dataplane",
			}),
		)
	})

	Describe("ValidateApprovedCiphers()", func() {
		approved := []common_tls.TlsCipher{
			common_tls.EcdheEcdsaAes128GcmSha256,
			common_tls.EcdheRsaAes128GcmSha256,
			common_tls.EcdheEcdsaAes256GcmSha384,
			common_tls.EcdheRsaAes256GcmSha384,
		}
		policy := func(ciphers ...common_tls.TlsCipher) *v1alpha1.MeshTLS {
			return &v1alpha1.MeshTLS{
				Rules: &[]v1alpha1.Rule{{
					Default: v1alpha1.Conf{TlsCiphers: &ciphers},
				}},
			}
		}

		It("accepts the approved suites", func() {
			verr := policy(approved...).ValidateApprovedCiphers(approved)
			Expect(verr.OrNil()).To(Succeed())
		})

		It("accepts a policy that sets no ciphers", func() {
			verr := (&v1alpha1.MeshTLS{}).ValidateApprovedCiphers(approved)
			Expect(verr.OrNil()).To(Succeed())
			verr = policy().ValidateApprovedCiphers(approved)
			Expect(verr.OrNil()).To(Succeed())
		})

		It("rejects a version range below TLS 1.2", func() {
			min := common_tls.TLSVersion10
			policy := &v1alpha1.MeshTLS{Rules: &[]v1alpha1.Rule{{
				Default: v1alpha1.Conf{TlsVersion: &common_tls.Version{Min: &min}},
			}}}
			verr := policy.ValidateApprovedCiphers(approved)
			Expect(verr.OrNil()).To(
				MatchError(ContainSubstring("below TLS 1.2")))
			Expect(verr.Violations[0].Field).To(Equal("tlsVersion"))

			max := common_tls.TLSVersion11
			policy = &v1alpha1.MeshTLS{Rules: &[]v1alpha1.Rule{{
				Default: v1alpha1.Conf{TlsVersion: &common_tls.Version{Max: &max}},
			}}}
			verr = policy.ValidateApprovedCiphers(approved)
			Expect(verr.OrNil()).To(
				MatchError(ContainSubstring("below TLS 1.2")))
		})

		It("accepts TLS 1.2 and an unset version", func() {
			min := common_tls.TLSVersion12
			policy := &v1alpha1.MeshTLS{Rules: &[]v1alpha1.Rule{{
				Default: v1alpha1.Conf{TlsVersion: &common_tls.Version{Min: &min}},
			}}}
			verr := policy.ValidateApprovedCiphers(approved)
			Expect(verr.OrNil()).To(Succeed())

			auto := common_tls.TLSVersionAuto
			policy = &v1alpha1.MeshTLS{Rules: &[]v1alpha1.Rule{{
				Default: v1alpha1.Conf{TlsVersion: &common_tls.Version{Min: &auto, Max: &auto}},
			}}}
			verr = policy.ValidateApprovedCiphers(approved)
			Expect(verr.OrNil()).To(Succeed())
		})

		DescribeTable("rejects a suite outside the approved list",
			func(cipher common_tls.TlsCipher) {
				verr := policy(cipher).ValidateApprovedCiphers(approved)
				Expect(verr.OrNil()).To(
					MatchError(ContainSubstring(string(cipher))))
				Expect(verr.Violations[0].Field).To(Equal("tlsCiphers"))
			},
			Entry("ECDSA ChaCha20-Poly1305", common_tls.EcdheEcdsaChacha20Poly1305),
			Entry("RSA ChaCha20-Poly1305", common_tls.EcdheRsaChacha20Poly1305),
		)
	})
})
