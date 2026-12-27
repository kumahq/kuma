package k8s_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	core_mesh "github.com/kumahq/kuma/v3/pkg/core/resources/apis/mesh"
	"github.com/kumahq/kuma/v3/pkg/plugins/secrets/k8s"
)

var _ = Describe("NewKubernetesMapper", func() {
	It("should return an error for a resource that is not a secret", func() {
		// given
		mapper := k8s.NewKubernetesMapper()

		// when
		obj, err := mapper(core_mesh.NewMeshResource(), "")

		// then
		Expect(err).To(MatchError(ContainSubstring("invalid type Mesh")))
		Expect(obj).To(BeNil())
	})
})
