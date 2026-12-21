package outbound_test

import (
	"fmt"
	"testing"
	"time"

	k8s "k8s.io/apimachinery/pkg/apis/meta/v1"

	common_api "github.com/kumahq/kuma/v3/api/common/v1alpha1"
	mesh_proto "github.com/kumahq/kuma/v3/api/mesh/v1alpha1"
	core_meta "github.com/kumahq/kuma/v3/pkg/core/metadata"
	"github.com/kumahq/kuma/v3/pkg/core/plugins"
	core_apis "github.com/kumahq/kuma/v3/pkg/core/resources/apis"
	core_mesh "github.com/kumahq/kuma/v3/pkg/core/resources/apis/mesh"
	meshservice_api "github.com/kumahq/kuma/v3/pkg/core/resources/apis/meshservice/api/v1alpha1"
	"github.com/kumahq/kuma/v3/pkg/plugins/policies"
	"github.com/kumahq/kuma/v3/pkg/plugins/policies/core/rules/outbound"
	meshtimeout_api "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshtimeout/api/v1alpha1"
	"github.com/kumahq/kuma/v3/pkg/test/resources/builders"
	"github.com/kumahq/kuma/v3/pkg/util/pointer"
	xds_context "github.com/kumahq/kuma/v3/pkg/xds/context"
)

func outboundWorkload(n int, section bool, overlaps int) (*meshtimeout_api.MeshTimeoutResourceList, xds_context.Resources) {
	plugins.InitAll(core_apis.NameToModule)
	plugins.InitAll(policies.NameToModule)
	resources := xds_context.NewResources()
	resources.MeshLocalResources[core_mesh.MeshType] = &core_mesh.MeshResourceList{
		Items: []*core_mesh.MeshResource{builders.Mesh().WithName("default").Build()},
	}
	services := &meshservice_api.MeshServiceResourceList{}
	resources.MeshLocalResources[meshservice_api.MeshServiceType] = services
	list := &meshtimeout_api.MeshTimeoutResourceList{Items: []*meshtimeout_api.MeshTimeoutResource{
		builders.MeshTimeout().WithName("mesh-default").WithTargetRef(builders.TargetRefMesh()).
			AddTo(builders.TargetRefMesh(), meshtimeout_api.Conf{
				ConnectionTimeout: pointer.To(k8s.Duration{Duration: 5 * time.Second}),
			}).Build(),
	}}
	for i := range n {
		name := fmt.Sprintf("svc-%04d", i)
		services.Items = append(services.Items, builders.MeshService().WithName(name).
			WithLabels(map[string]string{mesh_proto.DisplayName: name, mesh_proto.KubeNamespaceTag: "default"}).
			AddIntPortWithName(8080, 8080, core_meta.ProtocolHTTP, "http").Build())
		for j := range overlaps {
			tr := common_api.TargetRef{Kind: common_api.MeshService, Labels: pointer.To(map[string]string{
				mesh_proto.DisplayName: name, mesh_proto.KubeNamespaceTag: "default",
			})}
			if section {
				tr.SectionName = pointer.To("http")
			}
			list.Items = append(list.Items, builders.MeshTimeout().WithName(fmt.Sprintf("mt-%04d-%d", i, j)).
				WithTargetRef(builders.TargetRefMesh()).AddTo(tr, meshtimeout_api.Conf{
				IdleTimeout: pointer.To(k8s.Duration{Duration: time.Duration(10+j) * time.Second}),
			}).Build())
		}
	}
	return list, resources
}

func BenchmarkOutboundBuildRules(b *testing.B) {
	for _, n := range []int{1, 20, 100, 300} {
		for _, section := range []bool{false, true} {
			for _, overlaps := range []int{1, 3} {
				b.Run(fmt.Sprintf("N=%d/section=%v/overlaps=%d", n, section, overlaps), func(b *testing.B) {
					list, resources := outboundWorkload(n, section, overlaps)
					b.ReportAllocs()
					b.ResetTimer()
					for range b.N {
						if _, err := outbound.BuildRules(list, resources); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		}
	}
}
