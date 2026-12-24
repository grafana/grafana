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

	"github.com/grafana/grafana/apps/collections/pkg/apis/collections/v1alpha1"
)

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
	v1alpha1.RegisterStarsRoutes(mux, r)
	return mux
}

func (r *starsRoutes) AddStar(ctx context.Context, id resource.Identifier, req v1alpha1.AddStarRequest) (*v1alpha1.AddStarResponse, error) {
	return r.update(ctx, id, starItem{req.Path.Group, req.Path.Kind, req.Path.Id}, false)
}

func (r *starsRoutes) RemoveStar(ctx context.Context, id resource.Identifier, req v1alpha1.RemoveStarRequest) (*v1alpha1.RemoveStarResponse, error) {
	status, err := r.update(ctx, id, starItem{req.Path.Group, req.Path.Kind, req.Path.Id}, true)
	return (*v1alpha1.RemoveStarResponse)(status), err
}

func (r *starsRoutes) update(ctx context.Context, ident resource.Identifier, item starItem, remove bool) (*v1alpha1.AddStarResponse, error) {
	if r.client == nil {
		return nil, apierrors.NewServiceUnavailable("no connection to the API server is configured")
	}
	owner, ok := resource.ParseOwnerFromName(ident.Name)
	if !ok || owner.Owner != resource.UserResourceOwner {
		return nil, apierrors.NewBadRequest("only works with user stars")
	}
	stars, err := parentStars(routes.RequestFromContext(ctx).GetResource().GetRaw())
	if err != nil {
		return nil, err
	}
	// Retry against the latest object if a concurrent request changed this collection.
	for attempt := 1; ; attempt++ {
		err = r.write(ctx, ident, stars, item, remove)
		if err == nil {
			return &v1alpha1.AddStarResponse{
				ApiVersion: "v1", Kind: "Status", Metadata: metav1.ListMeta{}, Status: metav1.StatusSuccess, Code: http.StatusOK,
			}, nil
		}
		if !apierrors.IsConflict(err) || attempt == maxStarsAttempts {
			return nil, err
		}
		stars, err = r.client.Get(ctx, ident)
		if apierrors.IsNotFound(err) {
			stars, err = nil, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// maxStarsAttempts bounds how often a write that conflicts is made again.
const maxStarsAttempts = 3

// write applies the change to stars, the stored object or nil when there is none.
func (r *starsRoutes) write(ctx context.Context, ident resource.Identifier, stars *v1alpha1.Stars, item starItem, remove bool) error {
	if stars == nil {
		if remove {
			return nil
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
