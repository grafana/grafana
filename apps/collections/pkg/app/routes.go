package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"

	"github.com/grafana/grafana/apps/collections/pkg/v3apis/collections/v1alpha1"
)

// starsUpdatePattern is the subresource route the manifest declares, as a
// ServeMux pattern below the version.
const starsUpdatePattern = "/apis/" + v1alpha1.APIGroup + "/" + v1alpha1.APIVersion +
	"/namespaces/{namespace}/stars/{name}/update/{group}/{kind}/{id}"

// starsClient is what the update route needs of the stars API.
type starsClient interface {
	Get(ctx context.Context, identifier resource.Identifier) (*v1alpha1.Stars, error)
	Update(ctx context.Context, obj *v1alpha1.Stars, opts resource.UpdateOptions) (*v1alpha1.Stars, error)
	Delete(ctx context.Context, identifier resource.Identifier, opts resource.DeleteOptions) error
}

type starsRoutes struct {
	client starsClient
}

type starItem struct {
	group, kind, id string
}

func (r *starsRoutes) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT "+starsUpdatePattern, r.update)
	mux.HandleFunc("DELETE "+starsUpdatePattern, r.update)
	return mux
}

// update adds (PUT) or removes (DELETE) one starred item of the caller's own
// stars. The router has already authorized the caller for the named object and
// passes it as the parent; there is no parent while the user has no stars yet.
func (r *starsRoutes) update(w http.ResponseWriter, req *http.Request) {
	if r.client == nil {
		writeStatus(w, apierrors.NewServiceUnavailable("no connection to the API server is configured"))
		return
	}
	ident := resource.Identifier{Namespace: req.PathValue("namespace"), Name: req.PathValue("name")}
	owner, ok := resource.ParseOwnerFromName(ident.Name)
	if !ok || owner.Owner != resource.UserResourceOwner {
		writeStatus(w, apierrors.NewBadRequest("only works with user stars"))
		return
	}
	item := starItem{group: req.PathValue("group"), kind: req.PathValue("kind"), id: req.PathValue("id")}
	remove := req.Method == http.MethodDelete

	stars, err := parentStars(routes.RequestFromContext(req.Context()).GetResource().GetRaw())
	if err != nil {
		writeStatus(w, err)
		return
	}
	// The write is made against the version that was read, so a concurrent
	// write conflicts instead of being overwritten. A conflict reads the
	// object again and applies the change to what is stored now.
	ctx := req.Context()
	for attempt := 1; ; attempt++ {
		err = r.write(ctx, ident, stars, item, remove)
		if !apierrors.IsConflict(err) || attempt == maxStarsAttempts {
			writeStatus(w, err)
			return
		}
		stars, err = r.client.Get(ctx, ident)
		if apierrors.IsNotFound(err) {
			stars, err = nil, nil
		}
		if err != nil {
			writeStatus(w, err)
			return
		}
	}
}

// maxStarsAttempts bounds how often a write that conflicts is made again.
const maxStarsAttempts = 3

// write applies the change to stars, the stored object or nil when there is none.
func (r *starsRoutes) write(ctx context.Context, ident resource.Identifier, stars *v1alpha1.Stars, item starItem, remove bool) error {
	if stars == nil {
		if remove {
			return nil // nothing to remove from
		}
		stars = &v1alpha1.Stars{ObjectMeta: metav1.ObjectMeta{Name: ident.Name, Namespace: ident.Namespace}}
	} else {
		stars = stars.DeepCopy()
	}

	if remove {
		stars.Spec.Remove(item.group, item.kind, item.id)
	} else {
		stars.Spec.Add(item.group, item.kind, item.id)
	}

	if len(stars.Spec.Resource) == 0 {
		return r.client.Delete(ctx, ident, resource.DeleteOptions{})
	}
	// A collection-level create is not allowed for a user, so a first star is
	// an update to the name, which the store turns into a create. The client
	// reads the object first unless it is given a resource version, and "0"
	// asks the store for a create that conflicts with an existing object.
	resourceVersion := stars.ResourceVersion
	if resourceVersion == "" {
		resourceVersion = "0"
	}
	_, err := r.client.Update(ctx, stars, resource.UpdateOptions{ResourceVersion: resourceVersion})
	return err
}

// parentStars is the stored object, or nil when there is none.
func parentStars(raw []byte) (*v1alpha1.Stars, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	stars := &v1alpha1.Stars{}
	if err := json.Unmarshal(raw, stars); err != nil {
		return nil, apierrors.NewInternalError(fmt.Errorf("reading the stars object: %w", err))
	}
	return stars, nil
}

// writeStatus answers with a Status: a success for a nil error.
func writeStatus(w http.ResponseWriter, err error) {
	status := metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: metav1.StatusSuccess, Code: http.StatusOK}
	if err != nil {
		if apiStatus, ok := err.(apierrors.APIStatus); ok { //nolint:errorlint // the status error is the error itself
			status = apiStatus.Status()
		} else {
			status = apierrors.NewInternalError(err).Status()
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(int(status.Code))
	_ = json.NewEncoder(w).Encode(status)
}
