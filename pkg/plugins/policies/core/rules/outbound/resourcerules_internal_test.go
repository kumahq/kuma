package outbound

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	common_api "github.com/kumahq/kuma/v3/api/common/v1alpha1"
	"github.com/kumahq/kuma/v3/pkg/core/kri"
	core_meta "github.com/kumahq/kuma/v3/pkg/core/metadata"
	core_model "github.com/kumahq/kuma/v3/pkg/core/resources/model"
	"github.com/kumahq/kuma/v3/pkg/core/resources/registry"
	"github.com/kumahq/kuma/v3/pkg/plugins/policies/core/rules/common"
	"github.com/kumahq/kuma/v3/pkg/test/resources/builders"
	"github.com/kumahq/kuma/v3/pkg/test/resources/model"
	"github.com/kumahq/kuma/v3/pkg/util/pointer"
)

var _ = Describe("Relevant policy entries", func() {
	It("should include mesh and resource entries once each in policy order", func() {
		// given
		// AppendStrings makes duplicate entries observable, unlike timeout merging.
		type conf struct{ AppendStrings []string }
		mesh := builders.Mesh().WithName("default").Build()
		service := builders.MeshService().WithName("backend").AddIntPortWithName(80, 80, core_meta.ProtocolHTTP, "http").Build()
		resources := ruleResources{mesh, service, builders.MeshService().WithName("other-backend").AddIntPortWithName(80, 80, core_meta.ProtocolHTTP, "http").Build()}
		var entries []common.WithPolicyAttributes[ToEntry]
		for _, item := range []struct {
			name, origin string
			ref          common_api.TargetRef
		}{
			{"zone-mesh", "zone", builders.TargetRefMesh()},
			{"global-service", "global", common_api.TargetRef{Kind: common_api.MeshService, Labels: pointer.To(map[string]string{})}},
			{"global-section", "global", common_api.TargetRef{Kind: common_api.MeshService, Labels: pointer.To(map[string]string{}), SectionName: pointer.To("http")}},
			{"global-mesh", "global", builders.TargetRefMesh()},
		} {
			entries = append(entries, common.WithPolicyAttributes[ToEntry]{
				Entry:    &artificialToEntry{targetRef: item.ref, conf: conf{AppendStrings: []string{item.name}}},
				Meta:     &model.ResourceMeta{Name: item.name, Mesh: "default", Labels: map[string]string{"kuma.io/origin": item.origin}},
				TopLevel: builders.TargetRefMesh(),
			})
		}

		// when
		rules, err := buildRules(entries, resources)

		// then
		Expect(err).ToNot(HaveOccurred())
		Expect(rules[kri.From(service)].Conf).To(Equal([]any{conf{
			AppendStrings: []string{"global-mesh", "global-service", "zone-mesh"},
		}}))
		Expect(rules[kri.WithSectionName(kri.From(service), "http")].Conf).To(Equal([]any{conf{
			AppendStrings: []string{"global-mesh", "global-service", "global-section", "zone-mesh"},
		}}))
	})
})

type ruleResources []core_model.Resource

func (resources ruleResources) Get(id kri.Identifier) core_model.Resource {
	for _, resource := range resources {
		if kri.From(resource) == id {
			return resource
		}
	}
	return nil
}

func (resources ruleResources) ListOrEmpty(typ core_model.ResourceType) core_model.ResourceList {
	list := registry.Global().MustNewList(typ)
	for _, resource := range resources {
		if resource.Descriptor().Name == typ {
			Expect(list.AddItem(resource)).To(Succeed())
		}
	}
	return list
}
