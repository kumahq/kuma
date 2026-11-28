package outbound

import (
	"github.com/pkg/errors"

	common_api "github.com/kumahq/kuma/v3/api/common/v1alpha1"
	mesh_proto "github.com/kumahq/kuma/v3/api/mesh/v1alpha1"
	"github.com/kumahq/kuma/v3/pkg/core/kri"
	core_mesh "github.com/kumahq/kuma/v3/pkg/core/resources/apis/mesh"
	meshexternalservice_api "github.com/kumahq/kuma/v3/pkg/core/resources/apis/meshexternalservice/api/v1alpha1"
	meshmultizoneservice_api "github.com/kumahq/kuma/v3/pkg/core/resources/apis/meshmultizoneservice/api/v1alpha1"
	meshservice_api "github.com/kumahq/kuma/v3/pkg/core/resources/apis/meshservice/api/v1alpha1"
	core_model "github.com/kumahq/kuma/v3/pkg/core/resources/model"
	"github.com/kumahq/kuma/v3/pkg/plugins/policies/core/rules/common"
	"github.com/kumahq/kuma/v3/pkg/plugins/policies/core/rules/merge"
	"github.com/kumahq/kuma/v3/pkg/plugins/policies/core/rules/resolve"
	"github.com/kumahq/kuma/v3/pkg/plugins/policies/core/rules/subsetutils"
	meshhttproute_api "github.com/kumahq/kuma/v3/pkg/plugins/policies/meshhttproute/api/v1alpha1"
	"github.com/kumahq/kuma/v3/pkg/util/pointer"
)

type ResourceRule struct {
	Resource            core_model.ResourceMeta
	ResourceSectionName string
	Conf                []any
	Origin              []common.Origin

	// OriginByMatches is an auxiliary structure for MeshHTTPRoute rules. It's a mapping between the rule (identified
	// by the hash of rule's matches) and the origin of the MeshHTTPRoute policy that contributed the rule.
	OriginByMatches map[common_api.MatchesHash]common.Origin
}

type ResourceRules map[kri.Identifier]ResourceRule

func (rr ResourceRules) Compute(uri kri.Identifier, reader kri.ResourceReader) *ResourceRule {
	if rule, ok := rr[uri]; ok {
		return &rule
	}

	switch uri.ResourceType {
	case meshservice_api.MeshServiceType:
	case meshexternalservice_api.MeshExternalServiceType:
	case meshmultizoneservice_api.MeshMultiZoneServiceType:
	case meshhttproute_api.MeshHTTPRouteType:
	default:
		// For other resource types no further processing can produce a valid rule, so if nothing
		// was found above we return nil
		return nil
	}

	// If the resource has a sectionName, try again without it. For MeshService, MeshExternalService,
	// and MeshMultiZoneService this means checking rules at the service level instead of a specific
	// port. MeshHTTPRoute has no sectionName, so no special handling is needed
	if uri.SectionName != "" {
		return rr.Compute(kri.NoSectionName(uri), reader)
	}

	// If still not found, try computing rules for the Mesh
	meshID := kri.Identifier{
		ResourceType: core_mesh.MeshType,
		Name:         uri.Mesh,
	}

	if mesh := reader.Get(meshID); mesh != nil {
		return rr.Compute(kri.From(mesh), reader)
	}

	return nil
}

type ToEntry interface {
	common.BaseEntry
	GetTargetRef() common_api.TargetRef
}

// BuildRules constructs ResourceRules from the given policies and resource reader.
// It first extracts 'to' entries from the policies and then builds the rules based on these entries.
func BuildRules(policies core_model.ResourceList, reader kri.ResourceReader) (ResourceRules, error) {
	entries, err := GetEntries(policies, reader)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get 'to' entries")
	}
	return buildRules(entries, reader)
}

func GetEntries(policies core_model.ResourceList, reader kri.ResourceReader) ([]common.WithPolicyAttributes[ToEntry], error) {
	policiesWithTo, ok := common.Cast[core_model.PolicyWithToList](policies.GetItems())
	if !ok {
		return nil, nil
	}

	entries := []common.WithPolicyAttributes[ToEntry]{}

	for i, pwt := range policiesWithTo {
		items, err := buildToListWithRoutes(policies.GetItems()[i].GetMeta(), pwt, reader.ListOrEmpty(meshhttproute_api.MeshHTTPRouteType).GetItems())
		if err != nil {
			return nil, err
		}
		for j, item := range items {
			entries = append(entries, common.WithPolicyAttributes[ToEntry]{
				Entry:     item,
				Meta:      policies.GetItems()[i].GetMeta(),
				TopLevel:  pwt.GetTargetRef(),
				RuleIndex: j,
			})
		}
	}
	return entries, nil
}

func buildToListWithRoutes(meta core_model.ResourceMeta, policyWithTo core_model.PolicyWithToList, httpRoutes []core_model.Resource) ([]ToEntry, error) {
	if policyWithTo.GetTargetRef().Kind != common_api.MeshHTTPRoute {
		return toEntries(policyWithTo.GetToList()), nil
	}

	routeLabels := pointer.Deref(policyWithTo.GetTargetRef().Labels)
	if len(routeLabels) == 0 {
		return nil, errors.New("can't resolve MeshHTTPRoute policy")
	}

	targetSubset := subsetutils.NewSubset(routeLabels)
	var matchedRoutes []*meshhttproute_api.MeshHTTPRouteResource
	for _, route := range httpRoutes {
		if !targetSubset.IsSubset(subsetutils.NewSubset(route.GetMeta().GetLabels())) {
			continue
		}
		if !policySelectsByNamespace(meta, route.GetMeta()) {
			continue
		}
		if r, ok := route.(*meshhttproute_api.MeshHTTPRouteResource); ok {
			matchedRoutes = append(matchedRoutes, r)
		}
	}
	if len(matchedRoutes) == 0 {
		return nil, errors.New("can't resolve MeshHTTPRoute policy")
	}

	var entries []ToEntry
	for _, route := range matchedRoutes {
		for _, routeTo := range pointer.Deref(route.Spec.To) {
			targetRef := routeTo.TargetRef.ToTargetRef()
			if targetRef.Kind == common_api.MeshService && pointer.Deref(targetRef.Labels)[mesh_proto.DisplayName] == "" {
				return nil, errors.Errorf("can't resolve %s targetRef to a service: kuma.io/display-name label is required", routeTo.TargetRef.Kind)
			}
			for range routeTo.Rules {
				for _, to := range policyWithTo.GetToList() {
					entries = append(entries, &artificialToEntry{
						targetRef: targetRef,
						conf:      to.GetDefault(),
					})
				}
			}
		}
	}

	return entries, nil
}

func policySelectsByNamespace(policyMeta, resourceMeta core_model.ResourceMeta) bool {
	switch core_model.PolicyRole(policyMeta) {
	case mesh_proto.ConsumerPolicyRole, mesh_proto.WorkloadOwnerPolicyRole:
		ns, ok := policyMeta.GetLabels()[mesh_proto.KubeNamespaceTag]
		return ok && ns == resourceMeta.GetLabels()[mesh_proto.KubeNamespaceTag]
	default:
		return true
	}
}

func toEntries(items []core_model.PolicyItem) []ToEntry {
	entries := make([]ToEntry, 0, len(items))
	for _, item := range items {
		entries = append(entries, item)
	}
	return entries
}

type artificialToEntry struct {
	targetRef common_api.TargetRef
	conf      any
}

func (a *artificialToEntry) GetTargetRef() common_api.TargetRef {
	return a.targetRef
}

func (a *artificialToEntry) GetDefault() any {
	return a.conf
}

func buildRules[T interface {
	common.PolicyAttributes
	common.Entry[ToEntry]
}](list []T, reader kri.ResourceReader) (ResourceRules, error) {
	rules := ResourceRules{}
	if len(list) == 0 {
		return rules, nil
	}

	Sort(list)

	var resolvedItems []*withResolvedResource[T]
	for _, item := range list {
		rs := resolve.TargetRef(item.GetEntry().GetTargetRef(), item.GetResourceMeta(), reader)
		for _, r := range rs {
			resolvedItems = append(resolvedItems, &withResolvedResource[T]{entry: item, rs: r})
		}
	}

	indexed := map[kri.Identifier]core_model.Resource{}
	for _, i := range resolvedItems {
		indexed[i.rs.Identifier()] = i.rs.Resource
	}
	// A single target needs no index: every resolved item is a candidate.
	var byMesh map[string][]int
	var byResource map[kri.Identifier][]int
	if len(indexed) > 1 {
		byMesh = map[string][]int{}
		byResource = map[kri.Identifier][]int{}
		for pos, i := range resolvedItems {
			if i.rs.Resource.Descriptor().Name == core_mesh.MeshType {
				byMesh[i.rs.Resource.GetMeta().GetName()] = append(byMesh[i.rs.Resource.GetMeta().GetName()], pos)
			} else {
				byResource[kri.From(i.rs.Resource)] = append(byResource[kri.From(i.rs.Resource)], pos)
			}
		}
	}

	// we could've built ResourceRule for all resources in the cluster, but we only need to build rules for resources
	// that are part of the policy to reduce the size of the ResourceRules
	for uri, resource := range indexed {
		var relevant []T
		if len(indexed) == 1 {
			for _, policyItem := range resolvedItems {
				if policyItem.isRelevant(resource, uri.SectionName) {
					relevant = append(relevant, policyItem.entry)
				}
			}
		} else {
			mesh := resource.GetMeta().GetMesh()
			if resource.Descriptor().Name == core_mesh.MeshType {
				mesh = resource.GetMeta().GetName()
			}
			// Take relevant policy items in policy order.
			meshItems, resourceItems := byMesh[mesh], byResource[kri.From(resource)]
			for len(meshItems) > 0 || len(resourceItems) > 0 {
				var pos int
				if len(resourceItems) == 0 || len(meshItems) > 0 && meshItems[0] < resourceItems[0] {
					pos, meshItems = meshItems[0], meshItems[1:]
				} else {
					pos, resourceItems = resourceItems[0], resourceItems[1:]
				}
				if policyItem := resolvedItems[pos]; policyItem.isRelevant(resource, uri.SectionName) {
					relevant = append(relevant, policyItem.entry)
				}
			}
		}

		if len(relevant) > 0 {
			// merge all relevant confs into one, the order of merging is guaranteed by SortToEntries
			merged, err := merge.Entries(relevant)
			if err != nil {
				return nil, err
			}
			rules[uri] = ResourceRule{
				Resource:            resource.GetMeta(),
				ResourceSectionName: uri.SectionName,
				Conf:                merged,
				Origin:              common.Origins(relevant, true),
				OriginByMatches:     common.OriginByMatches(relevant),
			}
		}
	}

	return rules, nil
}

type withResolvedResource[T any] struct {
	entry T
	rs    *resolve.ResourceSection
}

// isRelevant returns true if the rs.resource is relevant to the other resource or section of the resource
func (rw *withResolvedResource[T]) isRelevant(other core_model.Resource, sectionName string) bool {
	switch itemDescriptorName := rw.rs.Resource.Descriptor().Name; itemDescriptorName {
	case core_mesh.MeshType:
		switch other.Descriptor().Name {
		case core_mesh.MeshType:
			return rw.rs.Resource.GetMeta().GetName() == other.GetMeta().GetName()
		default:
			return rw.rs.Resource.GetMeta().GetName() == other.GetMeta().GetMesh()
		}
	case meshservice_api.MeshServiceType, meshmultizoneservice_api.MeshMultiZoneServiceType:
		if other.Descriptor().Name != itemDescriptorName {
			return false
		}
		switch {
		case kri.WithSectionName(kri.From(rw.rs.Resource), rw.rs.SectionName) == kri.WithSectionName(kri.From(other), sectionName):
			return true
		case kri.From(rw.rs.Resource) == kri.From(other) && rw.rs.SectionName == "" && sectionName != "":
			return true
		default:
			return false
		}
	case meshexternalservice_api.MeshExternalServiceType:
		if other.Descriptor().Name != itemDescriptorName {
			return false
		}
		return kri.From(rw.rs.Resource) == kri.From(other)
	case meshhttproute_api.MeshHTTPRouteType:
		if other.Descriptor().Name != itemDescriptorName {
			return false
		}
		return kri.From(rw.rs.Resource) == kri.From(other)
	default:
		return false
	}
}
