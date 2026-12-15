package k8s

import (
	"context"
	"maps"
	"strings"
	"time"

	"github.com/pkg/errors"
	kube_apierrs "k8s.io/apimachinery/pkg/api/errors"
	kube_meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	kube_runtime "k8s.io/apimachinery/pkg/runtime"
	kube_client "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/kumahq/kuma/v2/api/mesh/v1alpha1"
	"github.com/kumahq/kuma/v2/pkg/core/resources/labels"
	core_model "github.com/kumahq/kuma/v2/pkg/core/resources/model"
	"github.com/kumahq/kuma/v2/pkg/core/resources/registry"
	"github.com/kumahq/kuma/v2/pkg/core/resources/store"
	k8s_common "github.com/kumahq/kuma/v2/pkg/plugins/common/k8s"
	k8s_model "github.com/kumahq/kuma/v2/pkg/plugins/resources/k8s/native/pkg/model"
	k8s_registry "github.com/kumahq/kuma/v2/pkg/plugins/resources/k8s/native/pkg/registry"
	"github.com/kumahq/kuma/v2/pkg/plugins/runtime/k8s/metadata"
	util_k8s "github.com/kumahq/kuma/v2/pkg/util/k8s"
)

func typeIsUnregistered(err error) bool {
	var typeErr *k8s_registry.UnknownTypeError
	return errors.As(err, &typeErr)
}

var _ store.ResourceStore = &KubernetesStore{}

type KubernetesStore struct {
	Client          kube_client.Client
	Converter       k8s_common.Converter
	Scheme          *kube_runtime.Scheme
	SystemNamespace string
	IsGlobal        bool
}

func NewStore(client kube_client.Client, scheme *kube_runtime.Scheme, converter k8s_common.Converter, systemNamespace string, isGlobal bool) (store.ResourceStore, error) {
	return &KubernetesStore{
		Client:          client,
		Converter:       converter,
		Scheme:          scheme,
		SystemNamespace: systemNamespace,
		IsGlobal:        isGlobal,
	}, nil
}

func (s *KubernetesStore) Create(ctx context.Context, r core_model.Resource, fs ...store.CreateOptionsFunc) error {
	opts := store.NewCreateOptions(fs...)
	obj, err := s.Converter.ToKubernetesObject(r)
	if err != nil {
		if typeIsUnregistered(err) {
			return errors.Errorf("cannot create instance of unregistered type %q", r.Descriptor().Name)
		}
		return errors.Wrap(err, "failed to convert core model into k8s counterpart")
	}
	name, namespace, err := k8sNameNamespace(opts.Name, obj.Scope())
	if err != nil {
		return err
	}

	labels, annotations := SplitLabelsAndAnnotations(opts.Labels, obj.GetAnnotations())
	obj.GetObjectMeta().SetLabels(labels)
	obj.GetObjectMeta().SetAnnotations(annotations)
	obj.SetMesh(opts.Mesh)
	obj.GetObjectMeta().SetName(name)
	obj.GetObjectMeta().SetNamespace(namespace)

	if opts.Owner != nil {
		k8sOwner, err := s.Converter.ToKubernetesObject(opts.Owner)
		if err != nil {
			return errors.Wrap(err, "failed to convert core model into k8s counterpart")
		}
		if err := controllerutil.SetOwnerReference(k8sOwner, obj, s.Scheme); err != nil {
			return errors.Wrap(err, "failed to set owner reference for object")
		}
	}

	if err := s.Client.Create(ctx, obj); err != nil {
		if kube_apierrs.IsAlreadyExists(err) {
			return store.ErrorResourceAlreadyExists(r.Descriptor().Name, opts.Name, opts.Mesh)
		}
		// k8sNameNamespace only splits the name, it doesn't validate it. The API
		// server is what rejects a name that is too long or not DNS-1123, and a
		// label value over 63 characters. Those are properties of the object, so
		// the same bytes fail every time and the caller has to drop it.
		if kube_apierrs.IsInvalid(err) {
			return store.ErrorInvalid(err.Error())
		}
		return errors.Wrap(err, "failed to create k8s resource")
	}
	err = s.Converter.ToCoreResource(obj, r)
	if err != nil {
		return errors.Wrap(err, "failed to convert k8s model into core counterpart")
	}
	return nil
}

func (s *KubernetesStore) Update(ctx context.Context, r core_model.Resource, fs ...store.UpdateOptionsFunc) error {
	opts := store.NewUpdateOptions(fs...)

	obj, err := s.Converter.ToKubernetesObject(r)
	if err != nil {
		if typeIsUnregistered(err) {
			return errors.Errorf("cannot update instance of unregistered type %q", r.Descriptor().Name)
		}
		return errors.Wrapf(err, "failed to convert core model of type %s into k8s counterpart", r.Descriptor().Name)
	}

	updateLabels := r.GetMeta().GetLabels()
	if opts.ModifyLabels {
		updateLabels = opts.Labels
	}
	labels, annotations := SplitLabelsAndAnnotations(updateLabels, obj.GetAnnotations())
	obj.GetObjectMeta().SetLabels(labels)
	obj.GetObjectMeta().SetAnnotations(annotations)
	obj.SetMesh(r.GetMeta().GetMesh())

	if err := s.Client.Update(ctx, obj); err != nil {
		if kube_apierrs.IsConflict(err) {
			return store.ErrorResourceConflict(r.Descriptor().Name, r.GetMeta().GetName(), r.GetMeta().GetMesh())
		}
		// Same as in Create: the API server, or the validating webhook it calls,
		// rejected the object itself, so the same bytes fail every time.
		if kube_apierrs.IsInvalid(err) {
			return store.ErrorInvalid(err.Error())
		}
		return errors.Wrap(err, "failed to update k8s resource")
	}
	err = s.Converter.ToCoreResource(obj, r)
	if err != nil {
		return errors.Wrap(err, "failed to convert k8s model into core counterpart")
	}
	return nil
}

func (s *KubernetesStore) Delete(ctx context.Context, r core_model.Resource, fs ...store.DeleteOptionsFunc) error {
	opts := store.NewDeleteOptions(fs...)

	// get object and validate mesh
	if err := s.Get(ctx, r, store.GetByKey(opts.Name, opts.Mesh)); err != nil {
		return err
	}

	obj, err := s.Converter.ToKubernetesObject(r)
	if err != nil {
		// Unregistered types can't exist in the first place, so deletion would automatically succeed.
		if typeIsUnregistered(err) {
			return nil
		}
		return errors.Wrapf(err, "failed to convert core model of type %s into k8s counterpart", r.Descriptor().Name)
	}

	name, namespace, err := k8sNameNamespace(opts.Name, obj.Scope())
	if err != nil {
		return err
	}
	obj.GetObjectMeta().SetName(name)
	obj.GetObjectMeta().SetNamespace(namespace)
	if err := s.Client.Delete(ctx, obj); err != nil {
		if kube_apierrs.IsNotFound(err) {
			return nil
		}
		return errors.Wrap(err, "failed to delete k8s resource")
	}
	return nil
}

func (s *KubernetesStore) Get(ctx context.Context, r core_model.Resource, fs ...store.GetOptionsFunc) error {
	opts := store.NewGetOptions(fs...)
	obj, err := s.Converter.ToKubernetesObject(r)
	if err != nil {
		if typeIsUnregistered(err) {
			return store.ErrorResourceNotFound(r.Descriptor().Name, opts.Name, opts.Mesh)
		}
		return errors.Wrapf(err, "failed to convert core model of type %s into k8s counterpart", r.Descriptor().Name)
	}
	name, namespace, err := k8sNameNamespace(opts.Name, obj.Scope())
	if err != nil {
		return err
	}
	// The admission webhook enforces this only in namespaces it selects, so enforce it on read too.
	if (s.IsGlobal || r.Descriptor().AllowedOnSystemNamespaceOnly) && namespace != "" && namespace != s.SystemNamespace {
		return store.ErrorResourceNotFound(r.Descriptor().Name, opts.Name, opts.Mesh)
	}
	if err := s.Client.Get(ctx, kube_client.ObjectKey{Namespace: namespace, Name: name}, obj); err != nil {
		if kube_apierrs.IsNotFound(err) {
			return store.ErrorResourceNotFound(r.Descriptor().Name, opts.Name, opts.Mesh)
		}
		return errors.Wrap(err, "failed to get k8s resource")
	}
	if err := s.Converter.ToCoreResource(obj, r); err != nil {
		return errors.Wrap(err, "failed to convert k8s model into core counterpart")
	}
	if opts.Version != "" && r.GetMeta().GetVersion() != opts.Version {
		return store.ErrorResourceConflict(r.Descriptor().Name, opts.Name, opts.Mesh)
	}
	if r.GetMeta().GetMesh() != opts.Mesh {
		return store.ErrorResourceNotFound(r.Descriptor().Name, opts.Name, opts.Mesh)
	}
	return nil
}

func (s *KubernetesStore) List(ctx context.Context, rs core_model.ResourceList, fs ...store.ListOptionsFunc) error {
	opts := store.NewListOptions(fs...)
	obj, err := s.Converter.ToKubernetesList(rs)
	if err != nil {
		if typeIsUnregistered(err) {
			return nil
		}
		return errors.Wrapf(err, "failed to convert core list model of type %s into k8s counterpart", rs.GetItemType())
	}
	if err := s.Client.List(ctx, obj); err != nil {
		return errors.Wrap(err, "failed to list k8s resources")
	}
	systemNamespaceOnly := s.IsGlobal || rs.NewItem().Descriptor().AllowedOnSystemNamespaceOnly
	predicate := func(r core_model.Resource) bool {
		// Same as in Get: objects that skipped the admission webhook must not be read.
		if ns := r.GetMeta().GetNameExtensions()[core_model.K8sNamespaceComponent]; systemNamespaceOnly && ns != "" && ns != s.SystemNamespace {
			return false
		}
		if opts.Mesh != "" && r.GetMeta().GetMesh() != opts.Mesh {
			return false
		}
		if opts.NameContains != "" && !strings.Contains(r.GetMeta().GetName(), opts.NameContains) {
			return false
		}
		return true
	}
	fullList, err := registry.Global().NewList(rs.GetItemType())
	if err != nil {
		return err
	}
	if err := s.Converter.ToCoreList(obj, fullList, predicate); err != nil {
		return errors.Wrap(err, "failed to convert k8s model into core counterpart")
	}

	for _, item := range fullList.GetItems() {
		_ = rs.AddItem(item)
	}

	rs.GetPagination().SetTotal(uint32(len(fullList.GetItems())))
	return nil
}

// k8sNameNamespace rejects a name Kubernetes cannot represent: the name is a
// property of the resource, so the same input always fails and the caller has to
// drop it rather than retry it.
func k8sNameNamespace(coreName string, scope k8s_model.Scope) (string, string, error) {
	if coreName == "" {
		return "", "", store.ErrorInvalid("name can't be empty")
	}
	switch scope {
	case k8s_model.ScopeCluster:
		return coreName, "", nil
	case k8s_model.ScopeNamespace:
		name, ns, err := util_k8s.CoreNameToK8sName(coreName)
		if err != nil {
			return "", "", store.ErrorInvalid(err.Error())
		}
		return name, ns, nil
	default:
		return "", "", errors.Errorf("unknown scope %s", scope)
	}
}

// Kuma resource labels are generally stored on Kubernetes as labels, except "kuma.io/display-name".
// We store it as an annotation because the resource name on k8s is limited by 253 and the label value is limited by 63.
func SplitLabelsAndAnnotations(coreLabels map[string]string, currentAnnotations map[string]string) (map[string]string, map[string]string) {
	labels := maps.Clone(coreLabels)
	annotations := maps.Clone(currentAnnotations)
	if annotations == nil {
		annotations = map[string]string{}
	}
	if v, ok := labels[v1alpha1.DisplayName]; ok {
		annotations[v1alpha1.DisplayName] = v
		delete(labels, v1alpha1.DisplayName)
	}
	// ServiceAccount object names are constrained by the DNS subdomain name specification, with a maximum length of 253 characters.
	// Since the source name can exceed this length, we are storing the full, original name as an annotation on the ServiceAccount object.
	// https://kubernetes.io/docs/tasks/configure-pod-container/configure-service-account/#use-multiple-service-accounts
	if v, ok := labels[metadata.KumaServiceAccount]; ok {
		annotations[metadata.KumaServiceAccount] = v
		delete(labels, metadata.KumaServiceAccount)
	}
	// Workload names can exceed 63 characters (up to 253), which exceeds label length limits.
	// Store as annotation similar to kuma.io/display-name.
	if v, ok := labels[metadata.KumaWorkload]; ok {
		annotations[metadata.KumaWorkload] = v
		delete(labels, metadata.KumaWorkload)
	}
	return labels, annotations
}

var _ core_model.ResourceMeta = &KubernetesMetaAdapter{}

type KubernetesMetaAdapter struct {
	kube_meta.ObjectMeta
	Mesh string

	// labels is the materialized label set: the object's stored labels, the entries
	// derived from annotations, and the control-plane-owned ones recomputed by
	// labels.EnforcedReadLabels. Callers MUST treat it as read-only - it is handed
	// out as is, and when the adapter came from cachingConverter a clone of it also
	// sits in the cache.
	labels map[string]string
}

// newMetaAdapter is the only place an adapter's labels are computed from a Kubernetes
// object. Taking rd and spec forces every conversion path to supply what
// labels.EnforcedReadLabels needs, so a new converter cannot silently skip the
// read-side recomputation. newMetaAdapterWithLabels is not a second computation: it
// only re-wraps a set this function already produced.
func newMetaAdapter(
	obj k8s_model.KubernetesObject,
	systemNamespace string,
	rd core_model.ResourceTypeDescriptor,
	spec core_model.ResourceSpec,
) *KubernetesMetaAdapter {
	objMeta := obj.GetObjectMeta()

	computed := maps.Clone(objMeta.GetLabels())
	if computed == nil {
		computed = map[string]string{}
	}
	if displayName, ok := objMeta.GetAnnotations()[v1alpha1.DisplayName]; ok {
		computed[v1alpha1.DisplayName] = displayName
	} else {
		computed[v1alpha1.DisplayName] = objMeta.GetName()
	}
	if sa, ok := objMeta.GetAnnotations()[metadata.KumaServiceAccount]; ok {
		computed[metadata.KumaServiceAccount] = sa
	}
	if workload, ok := objMeta.GetAnnotations()[metadata.KumaWorkload]; ok {
		computed[metadata.KumaWorkload] = workload
	}
	ns := labels.NewNamespace(objMeta.GetNamespace(), objMeta.GetNamespace() == systemNamespace)
	maps.Copy(computed, labels.EnforcedReadLabels(rd, spec, ns))

	return &KubernetesMetaAdapter{
		ObjectMeta: *objMeta,
		Mesh:       obj.GetMesh(),
		labels:     computed,
	}
}

func newMetaAdapterWithLabels(obj k8s_model.KubernetesObject, labels map[string]string) *KubernetesMetaAdapter {
	return &KubernetesMetaAdapter{
		ObjectMeta: *obj.GetObjectMeta(),
		Mesh:       obj.GetMesh(),
		labels:     labels,
	}
}

func (m *KubernetesMetaAdapter) GetName() string {
	if m.Namespace == "" { // it's cluster scoped object
		return m.Name
	}
	return util_k8s.K8sNamespacedNameToCoreName(m.Name, m.Namespace)
}

func (m *KubernetesMetaAdapter) GetNameExtensions() core_model.ResourceNameExtensions {
	return k8s_common.ResourceNameExtensions(m.Namespace, m.Name)
}

func (m *KubernetesMetaAdapter) GetVersion() string {
	return m.GetResourceVersion()
}

func (m *KubernetesMetaAdapter) GetMesh() string {
	return m.Mesh
}

func (m *KubernetesMetaAdapter) GetCreationTime() time.Time {
	return m.GetObjectMeta().GetCreationTimestamp().Time
}

func (m *KubernetesMetaAdapter) GetModificationTime() time.Time {
	return m.GetObjectMeta().GetCreationTimestamp().Time
}

// GetLabels returns the materialized label set built at construction time: the
// object's stored labels, the annotation-derived entries (display name, Kuma service
// account, Kuma workload), and the control-plane-owned ones recomputed by
// labels.EnforcedReadLabels. Callers MUST treat the returned map as read-only.
// Mutating it would corrupt both this adapter and, when the adapter was produced by
// cachingConverter, the cross-reconcile entry shared via the resourceVersion key.
func (m *KubernetesMetaAdapter) GetLabels() map[string]string {
	return m.labels
}

type KubeFactory interface {
	NewObject(r core_model.Resource) (k8s_model.KubernetesObject, error)
	NewList(rl core_model.ResourceList) (k8s_model.KubernetesList, error)
}

var _ KubeFactory = &SimpleKubeFactory{}

type SimpleKubeFactory struct {
	KubeTypes k8s_registry.TypeRegistry
}

func (f *SimpleKubeFactory) NewObject(r core_model.Resource) (k8s_model.KubernetesObject, error) {
	return f.KubeTypes.NewObject(r.GetSpec())
}

func (f *SimpleKubeFactory) NewList(rl core_model.ResourceList) (k8s_model.KubernetesList, error) {
	return f.KubeTypes.NewList(rl.NewItem().GetSpec())
}
