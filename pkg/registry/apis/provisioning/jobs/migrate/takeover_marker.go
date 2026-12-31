package migrate

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sync/errgroup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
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
	resourceGVRs := make([]schema.GroupVersionResource, len(ids))
	for i, id := range ids {
		client, gvr, err := clients.ForKind(ctx, schema.GroupVersionKind{Group: id.Group, Kind: id.Kind})
		if err != nil {
			return fmt.Errorf("get resource client for %s/%s: %w", id.Group, id.Kind, err)
		}
		resourceClients[i] = client
		resourceGVRs[i] = gvr
	}

	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(markConcurrency)
	for i, id := range ids {
		client, gvr := resourceClients[i], resourceGVRs[i]
		group.Go(func() error {
			if err := markResource(ctx, clients, client, gvr, id.Name, mark); err != nil {
				return fmt.Errorf("mark %s/%s %s for takeover: %w", id.Group, id.Kind, id.Name, err)
			}
			return nil
		})
	}
	return group.Wait()
}

// markResource writes the mark on the object that it read, so the update carries the
// resourceVersion. If another writer changed the object, the update conflicts and we read again.
// The preferred version converts a resource that is stored at another version, and the
// conversion can lose content. So we write through the version that the resource is stored at.
func markResource(ctx context.Context, clients resources.ResourceClients, client dynamic.ResourceInterface, gvr schema.GroupVersionResource, name, mark string) error {
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		obj, err := client.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}

		writeClient := client
		version, err := storedVersionToWrite(obj, gvr)
		if err != nil {
			return err
		}
		if version != "" {
			storedGVR := gvr
			storedGVR.Version = version
			writeClient, _, err = clients.ForResource(ctx, storedGVR)
			if err != nil {
				return fmt.Errorf("get client for version %s: %w", version, err)
			}
			obj, err = writeClient.Get(ctx, name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return nil
			}
			if err != nil {
				return err
			}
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
		updated, err := writeClient.Update(ctx, obj, metav1.UpdateOptions{})
		if err != nil {
			return err
		}
		if updated.GetAnnotations()[utils.AnnoKeyTakeoverBy] != mark {
			return errMarkNotKept
		}
		return nil
	})
}

// storedVersionToWrite returns the version to write a resource through, or an empty string
// when the version of gvr is already the one that the resource is stored at.
// A v0 resource is written as v1, like the export does, because v0 converts to v1 without loss.
func storedVersionToWrite(obj *unstructured.Unstructured, gvr schema.GroupVersionResource) (string, error) {
	stored, _, _ := unstructured.NestedString(obj.Object, "status", "conversion", "storedVersion")
	if stored == "" {
		if failed, _, _ := unstructured.NestedBool(obj.Object, "status", "conversion", "failed"); failed {
			return "", errors.New("conversion failed but no storedVersion available")
		}
		return "", nil
	}
	if strings.HasPrefix(stored, "v0") {
		stored = resources.DashboardResource.Version
	}
	if stored == gvr.Version {
		return "", nil
	}
	return stored, nil
}
