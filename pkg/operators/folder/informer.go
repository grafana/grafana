package folder

import (
	"context"
	"errors"
	"strconv"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/pager"

	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/infra/nats"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	usinformer "github.com/grafana/grafana/pkg/storage/unified/informer"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// queueGroup is the NATS queue group the controllers' subscriptions join, so each live notification
// reaches one replica.
const queueGroup = "folder-controller"

// newFolderInformer follows folders from a keys-only snapshot plus live notifications. It starts in
// re-list-only mode when the subscription cannot open, rather than blocking readiness on it, and
// stays there without a subscriber. A server that cannot serve keys is listed in pages through page.
func newFolderInformer(subscriber nats.Subscriber, keys keysapi.Lister, page pageFunc, resync time.Duration) *usinformer.Informer {
	newObject := func(ns, name string) runtime.Object {
		return &foldersv1.Folder{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}}
	}
	list := func(ctx context.Context) ([]runtime.Object, int64, error) {
		return listFolderKeys(ctx, keys, page)
	}
	inf := usinformer.NewInformer(subscriber, folderGVR, "", resync, queueGroup, nil, newObject, list)
	inf.AllowDegradedStart()
	inf.SetObjectUpdater(stampResourceVersion)
	return inf
}

// stampResourceVersion gives a live event the version a re-list reports for the same change, so the
// controller can tell a resync of a folder it already handled from a new one.
func stampResourceVersion(obj runtime.Object, evt *resourcepb.WatchNotification) runtime.Object {
	if acc, err := meta.Accessor(obj); err == nil && evt.ResourceVersion > 0 {
		acc.SetResourceVersion(strconv.FormatInt(evt.ResourceVersion, 10))
	}
	return obj
}

// pageFunc reads one page of a folder LIST.
type pageFunc func(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error)

// listFolderKeys projects a keys snapshot to the objects the informer diffs. A server that does not
// serve keys, such as a storage server older than this client, is listed in full instead, because
// failing would keep the controller from ever starting.
func listFolderKeys(ctx context.Context, keys keysapi.Lister, page pageFunc) ([]runtime.Object, int64, error) {
	listRV, seq := keys.ListKeys(ctx)
	var out []runtime.Object
	for key, err := range seq {
		if errors.Is(err, keysapi.ErrUnsupported) {
			return listFolderPages(ctx, page)
		}
		if err != nil {
			// A partial snapshot would report the remaining folders as deleted.
			return nil, 0, err
		}
		out = append(out, folderIdentity(key.Namespace, key.Name, key.ResourceVersion))
	}
	return out, listRV, nil
}

// listFolderPages lists every folder in pages and keeps only each one's identity.
func listFolderPages(ctx context.Context, page pageFunc) ([]runtime.Object, int64, error) {
	var listRV int64
	capture := func(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error) {
		obj, err := page(ctx, opts)
		if err == nil && listRV == 0 {
			if acc, aerr := meta.ListAccessor(obj); aerr == nil {
				listRV, _ = strconv.ParseInt(acc.GetResourceVersion(), 10, 64)
			}
		}
		return obj, err
	}
	p := pager.New(capture)
	// An unpaginated retry would come back capped by the server, which the informer would take for the
	// whole set and report the rest as deleted.
	p.FullListIfExpired = false
	var out []runtime.Object
	err := p.EachListItem(ctx, metav1.ListOptions{Limit: 500}, func(obj runtime.Object) error {
		acc, err := meta.Accessor(obj)
		if err != nil {
			return err
		}
		out = append(out, folderIdentity(acc.GetNamespace(), acc.GetName(), acc.GetResourceVersion()))
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return out, listRV, nil
}

func folderIdentity(namespace, name, resourceVersion string) runtime.Object {
	return &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{
		Namespace: namespace, Name: name, ResourceVersion: resourceVersion,
	}}
}
