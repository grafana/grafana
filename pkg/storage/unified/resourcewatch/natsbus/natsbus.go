// Package natsbus connects the SDK subscriber to unified storage notifications.
package natsbus

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/grafana/grafana-app-sdk/resourcebus"
	sdknats "github.com/grafana/grafana-app-sdk/resourcebus/nats"
	natsclient "github.com/nats-io/nats.go"
	"google.golang.org/protobuf/proto"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/resourcewatch"
)

// ProvideSubscriber adapts the host's NATS connection when NATS is enabled.
// Resolve the connection at subscription time so LIST recovery can start
// while the host is still connecting to the broker.
func ProvideSubscriber(sub nats.Subscriber, opts ...sdknats.SubscriberOption) (resourcebus.Subscriber, error) {
	if !nats.Enabled(sub) {
		return nil, nil
	}
	host, ok := sub.(interface {
		Connection(context.Context) (*natsclient.Conn, error)
	})
	if !ok {
		return nil, errors.New("nats subscriber does not expose a connection for the SDK")
	}
	return &subscriber{connection: host.Connection, opts: opts}, nil
}

type subscriber struct {
	connection func(context.Context) (*natsclient.Conn, error)
	opts       []sdknats.SubscriberOption
}

func (s *subscriber) Subscribe(ctx context.Context, gvr schema.GroupVersionResource, namespace string,
	handler func(context.Context, resourcebus.Event), opts ...resourcebus.SubscribeOption) (resourcebus.Subscription, error) {
	conn, err := s.connection(ctx)
	if err != nil {
		return nil, err
	}
	bus, err := sdknats.NewSubscriber(conn, resourcewatch.Subject, decodeNotification, s.opts...)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", resourcebus.ErrSubscriptionRejected, err)
	}
	return bus.Subscribe(ctx, gvr, namespace, handler, opts...)
}

func decodeNotification(_ string, data []byte) (resourcebus.Event, error) {
	var notification resourcepb.WatchNotification
	if err := proto.Unmarshal(data, &notification); err != nil {
		return resourcebus.Event{}, err
	}
	verb, ok := verbs[notification.Type]
	if !ok {
		return resourcebus.Event{}, fmt.Errorf("unknown resource notification type %s", notification.Type)
	}
	if notification.Name == "" {
		return resourcebus.Event{}, errors.New("resource notification has no name")
	}
	return resourcebus.Event{
		Verb:            verb,
		Namespace:       notification.Namespace,
		Name:            notification.Name,
		ResourceVersion: strconv.FormatInt(notification.ResourceVersion, 10),
	}, nil
}

var verbs = map[resourcepb.WatchNotification_Type]resourcebus.Verb{
	resourcepb.WatchNotification_ADDED:    resourcebus.VerbAdded,
	resourcepb.WatchNotification_MODIFIED: resourcebus.VerbModified,
	resourcepb.WatchNotification_DELETED:  resourcebus.VerbDeleted,
}
