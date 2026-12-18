package dashboard

import (
	"context"
	"encoding/json"
	"errors"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metainternalversion "k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	requestcontext "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/apiserver/pkg/warning"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/libraryelements"
)

type libraryPanelAuthorizer func(ctx context.Context, obj runtime.Object, verb, namespace string) error
type libraryPanelUpdateAuthorizer func(ctx context.Context, oldObj, newObj runtime.Object, namespace string) error
type libraryPanelDeleteValidator func(ctx context.Context, name, namespace string) error
type libraryPanelFolderValidator func(ctx context.Context, obj runtime.Object) error

type libraryPanelStorage interface {
	rest.Storage
	rest.Getter
	rest.Lister
	rest.CreaterUpdater
	rest.GracefulDeleter
}

// libraryPanelAccessStorage enforces writes at the storage boundary.
// App-platform API servers do not reliably populate old objects for
// update/delete admission, so admission alone can otherwise allow those writes.
// Materializing UpdatedObjectInfo here also gives PATCH the existing object it
// needs before the unified store performs the update.
type libraryPanelAccessStorage struct {
	store           libraryPanelStorage
	table           rest.TableConvertor
	authorize       libraryPanelAuthorizer
	authorizeUpdate libraryPanelUpdateAuthorizer
	validateDelete  libraryPanelDeleteValidator
	validateFolder  libraryPanelFolderValidator
}

var (
	_ libraryPanelStorage = (*libraryPanelAccessStorage)(nil)
	_ rest.TableConvertor = (*libraryPanelAccessStorage)(nil)
	_ rest.Watcher        = (*libraryPanelAccessStorageWithWatch)(nil)
)

type libraryPanelAccessStorageWithWatch struct {
	*libraryPanelAccessStorage
	watcher rest.Watcher
}

func newLibraryPanelAccessStorage(
	store libraryPanelStorage,
	authorize libraryPanelAuthorizer,
	authorizeUpdate libraryPanelUpdateAuthorizer,
	validateDelete libraryPanelDeleteValidator,
	validateFolder libraryPanelFolderValidator,
) libraryPanelStorage {
	table, _ := store.(rest.TableConvertor)
	storage := &libraryPanelAccessStorage{
		store:           store,
		table:           table,
		authorize:       authorize,
		authorizeUpdate: authorizeUpdate,
		validateDelete:  validateDelete,
		validateFolder:  validateFolder,
	}
	watcher, canWatch := store.(rest.Watcher)
	if canWatch {
		return &libraryPanelAccessStorageWithWatch{
			libraryPanelAccessStorage: storage,
			watcher:                   watcher,
		}
	}
	return storage
}

func (s *libraryPanelAccessStorage) New() runtime.Object     { return s.store.New() }
func (s *libraryPanelAccessStorage) NewList() runtime.Object { return s.store.NewList() }
func (s *libraryPanelAccessStorage) Destroy()                { s.store.Destroy() }

func (s *libraryPanelAccessStorage) NamespaceScoped() bool { return true }

func (s *libraryPanelAccessStorage) GetSingularName() string { return "librarypanel" }

func (s *libraryPanelAccessStorage) ConvertToTable(ctx context.Context, object runtime.Object, tableOptions runtime.Object) (*metav1.Table, error) {
	if s.table == nil {
		return nil, apierrors.NewInternalError(nil)
	}
	return s.table.ConvertToTable(ctx, object, tableOptions)
}

func (s *libraryPanelAccessStorage) Get(ctx context.Context, name string, options *metav1.GetOptions) (runtime.Object, error) {
	return s.store.Get(ctx, name, options)
}

func (s *libraryPanelAccessStorage) List(ctx context.Context, options *metainternalversion.ListOptions) (runtime.Object, error) {
	return s.store.List(ctx, options)
}

func (s *libraryPanelAccessStorageWithWatch) Watch(ctx context.Context, options *metainternalversion.ListOptions) (watch.Interface, error) {
	return s.watcher.Watch(ctx, options)
}

func (s *libraryPanelAccessStorage) Create(ctx context.Context, obj runtime.Object, createValidation rest.ValidateObjectFunc, options *metav1.CreateOptions) (runtime.Object, error) {
	if err := s.authorize(ctx, obj, utils.VerbCreate, requestcontext.NamespaceValue(ctx)); err != nil {
		return nil, err
	}
	if err := s.validateFolder(ctx, obj); err != nil {
		return nil, err
	}
	syncLibraryPanelSettings(obj, nil)
	if options != nil {
		warnOnAlphaLibraryPanelSchema(ctx, obj, options.FieldValidation)
	}
	return s.store.Create(ctx, obj, createValidation, options)
}

func (s *libraryPanelAccessStorage) Update(ctx context.Context, name string, objInfo rest.UpdatedObjectInfo, createValidation rest.ValidateObjectFunc, updateValidation rest.ValidateObjectUpdateFunc, forceAllowCreate bool, options *metav1.UpdateOptions) (runtime.Object, bool, error) {
	namespace := requestcontext.NamespaceValue(ctx)
	// Resolve existence independently of the caller's read permission. A 404
	// caused by a hidden existing panel must never turn an update into a create.
	lookupCtx := identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	oldObj, err := s.store.Get(lookupCtx, name, &metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return nil, false, err
		}
		// Complete unified storage allows PUT to create a missing object. Authorize
		// that path as a create, including its destination folder, before delegating.
		newObj, updateErr := objInfo.UpdatedObject(ctx, s.store.New())
		if updateErr != nil {
			return nil, false, updateErr
		}
		if updateErr = s.authorize(ctx, newObj, utils.VerbCreate, namespace); updateErr != nil {
			return nil, false, updateErr
		}
		if updateErr = s.validateFolder(ctx, newObj); updateErr != nil {
			return nil, false, updateErr
		}
		syncLibraryPanelSettings(newObj, nil)
		if options != nil {
			warnOnAlphaLibraryPanelSchema(ctx, newObj, options.FieldValidation)
		}
		// If another request creates the panel after our lookup, make the caller
		// retry so the next attempt uses update authorization for that object.
		createInfo := rest.DefaultUpdatedObjectInfo(newObj, func(_ context.Context, obj, actualOld runtime.Object) (runtime.Object, error) {
			accessor, accessErr := meta.Accessor(actualOld)
			if accessErr != nil {
				return nil, accessErr
			}
			if accessor.GetResourceVersion() != "" {
				return nil, apierrors.NewConflict(schema.GroupResource{Group: "dashboard.grafana.app", Resource: "librarypanels"}, name, errors.New("library panel appeared during create-on-update; retry"))
			}
			return obj, nil
		})
		return s.store.Update(ctx, name, createInfo, createValidation, updateValidation, forceAllowCreate, options)
	}
	// Keep the fetched object immutable so a patch transformer that mutates its
	// input cannot erase the source folder before move authorization runs.
	newObj, err := objInfo.UpdatedObject(ctx, oldObj.DeepCopyObject())
	if err != nil {
		return nil, false, err
	}
	if err := s.authorizeUpdate(ctx, oldObj, newObj, namespace); err != nil {
		return nil, false, err
	}
	oldName, oldFolder, err := libraryPanelAuthorizationTarget(oldObj)
	if err != nil {
		return nil, false, err
	}
	newName, newFolder, err := libraryPanelAuthorizationTarget(newObj)
	if err != nil {
		return nil, false, err
	}
	if (oldName != newName || oldFolder != newFolder) && newFolder != accesscontrol.GeneralFolderUID {
		if err := s.validateFolder(ctx, newObj); err != nil {
			return nil, false, err
		}
	}

	syncLibraryPanelSettings(newObj, oldObj)
	if options != nil {
		warnOnAlphaLibraryPanelSchema(ctx, newObj, options.FieldValidation)
	}
	return s.store.Update(
		ctx,
		name,
		rest.DefaultUpdatedObjectInfo(newObj),
		createValidation,
		updateValidation,
		forceAllowCreate,
		options,
	)
}

func warnOnAlphaLibraryPanelSchema(ctx context.Context, obj runtime.Object, fieldValidation string) {
	// Beta requests already apply their own validation before reaching this store.
	info, ok := requestcontext.RequestInfoFrom(ctx)
	if !ok || info.APIVersion != dashv0.VERSION || fieldValidation == metav1.FieldValidationIgnore {
		return
	}
	panel, ok := obj.(*dashv0.LibraryPanel)
	if !ok {
		return
	}
	spec, err := libraryelements.ToCanonicalLibraryPanelSpec(panel)
	if err == nil {
		var data []byte
		data, err = json.Marshal(spec)
		if err == nil {
			err = dashv1.ValidateLibraryPanelSpec(data).ToAggregate()
		}
	}
	if err != nil {
		warning.AddWarning(ctx, "", err.Error())
	}
}

func syncLibraryPanelSettings(obj, previous runtime.Object) {
	panel, ok := obj.(*dashv0.LibraryPanel)
	if !ok {
		return
	}
	old, _ := previous.(*dashv0.LibraryPanel)
	mirror := panel.Spec.AdditionalProperties
	hasStatus := panel.Status != nil && panel.Status.Missing.Object != nil
	switch {
	case hasStatus && (mirror == nil || old != nil &&
		apiequality.Semantic.DeepEqual(mirror, old.Spec.AdditionalProperties) &&
		(old.Status == nil || old.Status.Missing.Object == nil || !apiequality.Semantic.DeepEqual(panel.Status.Missing.Object, old.Status.Missing.Object))):
		// Old clients edit settings in status, including sending {} to clear them.
		if mirror != nil || len(panel.Status.Missing.Object) != 0 {
			panel.Spec.AdditionalProperties = panel.Status.Missing.DeepCopy()
		}
		return
	case mirror == nil && old != nil:
		// A client that knows neither representation did not ask to delete settings.
		mirror = old.Spec.AdditionalProperties
		if old.Status != nil && old.Status.Missing.Object != nil {
			mirror = &old.Status.Missing
		}
		if mirror != nil {
			panel.Spec.AdditionalProperties = mirror.DeepCopy()
		}
	}
	if mirror == nil {
		return
	}
	if panel.Status == nil {
		panel.Status = &dashv0.LibraryPanelStatus{}
	}
	panel.Status.Missing = *mirror.DeepCopy()
}

func (s *libraryPanelAccessStorage) Delete(ctx context.Context, name string, deleteValidation rest.ValidateObjectFunc, options *metav1.DeleteOptions) (runtime.Object, bool, error) {
	namespace := requestcontext.NamespaceValue(ctx)
	// The lookup only materializes the panel's authorization target. In legacy
	// storage, Get applies the independent read permission, but delete must remain
	// available to roles that grant delete without read. Use a namespace-scoped
	// service identity for the lookup, then authorize and delete as the caller.
	lookupCtx := identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace)
	obj, err := s.store.Get(lookupCtx, name, &metav1.GetOptions{})
	if err != nil {
		return nil, false, err
	}
	if err := s.authorize(ctx, obj, utils.VerbDelete, namespace); err != nil {
		return nil, false, err
	}
	if err := s.validateDelete(ctx, name, namespace); err != nil {
		return nil, false, err
	}
	return s.store.Delete(ctx, name, deleteValidation, options)
}
