package migrate

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sync/errgroup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/util/retry"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

const markConcurrency = 8

// errMarkNotKept means the server accepted the write but did not store the mark.
// The server ignores a takeoverBy write from a caller that it does not know as the provisioning identity.
var errMarkNotKept = errors.New("the server did not keep the takeoverBy mark")

// TakeoverMarker marks unmanaged resources, so the repository can take them over in a later sync.
type TakeoverMarker interface {
	// MarkForTakeover sets the takeoverBy annotation on each resource for the repository.
	// It skips resources that do not exist or that a manager already owns.
	MarkForTakeover(ctx context.Context, repo *provisioning.Repository, ids []resources.ResourceIdentifier) error
}

type takeoverMarker struct {
	clients resources.ClientFactory
}

func NewTakeoverMarker(clients resources.ClientFactory) TakeoverMarker {
	return &takeoverMarker{clients: clients}
}

func (m *takeoverMarker) MarkForTakeover(ctx context.Context, repo *provisioning.Repository, ids []resources.ResourceIdentifier) error {
	if len(ids) == 0 {
		return nil
	}

	namespace := repo.GetNamespace()
	clients, err := m.clients.Clients(ctx, namespace)
	if err != nil {
		return fmt.Errorf("get clients: %w", err)
	}

	ctx, _, err = identity.WithProvisioningIdentity(ctx, namespace)
	if err != nil {
		return fmt.Errorf("unable to use provisioning identity: %w", err)
	}

	mark := resources.TakeoverMark(resources.RepoRef{Name: repo.GetName(), UID: string(repo.GetUID())})

	// Resolve every client first. An early return after a goroutine has started
	// would leave that goroutine running.
	resourceClients := make([]dynamic.ResourceInterface, len(ids))
	for i, id := range ids {
		client, _, err := clients.ForKind(ctx, schema.GroupVersionKind{Group: id.Group, Kind: id.Kind})
		if err != nil {
			return fmt.Errorf("get resource client for %s/%s: %w", id.Group, id.Kind, err)
		}
		resourceClients[i] = client
	}

	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(markConcurrency)
	for i, id := range ids {
		client := resourceClients[i]
		group.Go(func() error {
			if err := markResource(ctx, client, id.Name, mark); err != nil {
				return fmt.Errorf("mark %s/%s %s for takeover: %w", id.Group, id.Kind, id.Name, err)
			}
			return nil
		})
	}
	return group.Wait()
}

// markResource writes the mark on the object that it read, so the update carries the
// resourceVersion. If another writer changed the object, the update conflicts and we read again.
func markResource(ctx context.Context, client dynamic.ResourceInterface, name, mark string) error {
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		obj, err := client.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}

		meta, err := utils.MetaAccessor(obj)
		if err != nil {
			return err
		}
		if _, managed := meta.GetManagerProperties(); managed {
			return nil
		}
		if meta.GetAnnotation(utils.AnnoKeyTakeoverBy) == mark {
			return nil
		}

		meta.SetAnnotation(utils.AnnoKeyTakeoverBy, mark)
		updated, err := client.Update(ctx, obj, metav1.UpdateOptions{})
		if err != nil {
			return err
		}
		if updated.GetAnnotations()[utils.AnnoKeyTakeoverBy] != mark {
			return errMarkNotKept
		}
		return nil
	})
}
