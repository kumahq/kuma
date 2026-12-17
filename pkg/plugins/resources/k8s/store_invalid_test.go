package k8s_test

import (
	"context"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	kube_core "k8s.io/api/core/v1"
	kube_apierrs "k8s.io/apimachinery/pkg/api/errors"

	common_api "github.com/kumahq/kuma/v3/api/common/v1alpha1"
	"github.com/kumahq/kuma/v3/pkg/core/resources/labels"
	"github.com/kumahq/kuma/v3/pkg/core/resources/store"
	meshtimeout_api "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshtimeout/api/v1alpha1"
	_ "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshtimeout/k8s/v1alpha1"
	"github.com/kumahq/kuma/v3/pkg/plugins/resources/k8s"
)

var _ = Describe("KubernetesStore objects the API server rejects", func() {
	const systemNamespace = "kuma-system"

	BeforeEach(func() {
		err := k8sClient.Create(context.Background(), &kube_core.Namespace{Name: systemNamespace})
		if !kube_apierrs.IsAlreadyExists(err) {
			Expect(err).ToNot(HaveOccurred())
		}
	})

	// KDS NACKs a resource the store rejects as invalid instead of failing the
	// whole sync, so the API server's verdict has to come back as ErrorInvalid.
	It("should return ErrorInvalid for an update the API server rejects", func() {
		// given
		s, err := k8s.NewStore(k8sClient, k8sClientScheme, k8s.NewSimpleConverter(systemNamespace, labels.ControlPlane{}), systemNamespace, false)
		Expect(err).ToNot(HaveOccurred())
		r := meshtimeout_api.NewMeshTimeoutResource()
		r.Spec = &meshtimeout_api.MeshTimeout{
			TargetRef: &common_api.TopLevelTargetRef{Kind: common_api.TopLevelTargetRefKindMesh},
		}
		Expect(s.Create(context.Background(), r, store.CreateByKey("invalid-update."+systemNamespace, "default"))).To(Succeed())

		// when the update carries a label value over 63 characters
		err = s.Update(context.Background(), r, store.UpdateWithLabels(map[string]string{"test.kuma.io/marker": strings.Repeat("a", 64)}))

		// then
		Expect(store.IsInvalid(err)).To(BeTrue(), "%v", err)
	})
})
