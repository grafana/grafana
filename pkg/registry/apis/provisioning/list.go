package provisioning

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	authlib "github.com/grafana/authlib/types"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/grafana/grafana/apps/provisioning/pkg/apis/auth"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// TODO: Rename to resources as it's not clear that we are returning here is repository resources
type listConnector struct {
	getter  RepoGetter
	lister  resources.ResourceLister
	visible resources.VisibleResourceLister
	// manage decides who gets the whole list: whoever can manage the repository.
	manage auth.AccessChecker
}

func NewListConnector(getter RepoGetter, lister resources.ResourceLister, visible resources.VisibleResourceLister, manage auth.AccessChecker) *listConnector {
	return &listConnector{getter: getter, lister: lister, visible: visible, manage: manage}
}

func (*listConnector) New() runtime.Object {
	return &provisioning.ResourceList{}
}

func (*listConnector) Destroy() {}

func (*listConnector) ProducesMIMETypes(verb string) []string {
	return []string{"application/json"}
}

func (*listConnector) ProducesObject(verb string) any {
	return &provisioning.ResourceList{}
}

func (*listConnector) ConnectMethods() []string {
	return []string{http.MethodGet}
}

func (*listConnector) NewConnectOptions() (runtime.Object, bool, string) {
	return nil, false, ""
}

func (s *listConnector) Connect(ctx context.Context, name string, opts runtime.Object, responder rest.Responder) (http.Handler, error) {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		listOpts, err := listOptionsFromQuery(r.URL.Query())
		if err != nil {
			responder.Error(err)
			return
		}

		ns := request.NamespaceValue(ctx)
		rsp, err := s.list(ctx, ns, name, listOpts)
		if err != nil {
			responder.Error(err)
		} else {
			responder.Object(200, rsp)
		}
	}), nil
}

// list returns everything the repository manages to a caller that can manage it. Anyone else gets
// the dashboards and folders they can read, so links in the repository's docs work for them too.
func (s *listConnector) list(ctx context.Context, namespace, name string, opts resources.ListOptions) (*provisioning.ResourceList, error) {
	err := s.manage.Check(ctx, authlib.CheckRequest{
		Verb:      utils.VerbUpdate,
		Group:     provisioning.GROUP,
		Resource:  provisioning.RepositoryResourceInfo.GetName(),
		Name:      name,
		Namespace: namespace,
	}, "")
	// Only storage errors are gRPC statuses. A failed check can wrap a deadline next to its 403,
	// which the gRPC conversion would turn into a 500.
	if err == nil {
		rsp, err := s.lister.List(ctx, namespace, name, opts)
		return rsp, resource.StatusErrorFromGRPC(err)
	}
	// Only a denial lets a person see part of the list: a failed check is returned, so whoever can
	// manage the repository never gets a part for a whole. Automation syncs and cleans up from this
	// list, so it gets all of it or an error.
	caller, ok := authlib.AuthInfoFrom(ctx)
	if !auth.IsPermissionDenied(err) || !ok || !authlib.IsIdentityType(caller.GetIdentityType(), authlib.TypeUser, authlib.TypeAnonymous) {
		return nil, err
	}
	rsp, err := s.visible.ListVisible(ctx, namespace, name, opts)
	return rsp, resource.StatusErrorFromGRPC(err)
}

// listOptionsFromQuery reads the paging parameters. Neither is required: without them the whole
// list is returned, as it was before paging existed.
func listOptionsFromQuery(query url.Values) (resources.ListOptions, error) {
	opts := resources.ListOptions{Continue: query.Get("continue")}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || limit < 0 {
			return opts, apierrors.NewBadRequest(fmt.Sprintf("invalid limit %q: expected a non-negative integer", raw))
		}
		opts.Limit = limit
	}
	return opts, nil
}

var (
	_ rest.Storage         = (*listConnector)(nil)
	_ rest.Connecter       = (*listConnector)(nil)
	_ rest.StorageMetadata = (*listConnector)(nil)
)
