// Package legacywatch announces writes to the legacy SQL tables on the NATS bus,
// for resources that are not (or not yet only) stored in unified storage. Unified
// storage announces its own writes on resourcewatch.Subject; these go to
// resourcewatch.LegacySubject with the same WatchNotification payload.
//
// Coverage is deliberately incomplete: announcing must add little or no load to
// the legacy database, so a change that would need extra queries to name its
// subjects is skipped. Consumers must re-list periodically. Not announced:
//   - lastSeenAt updates, which follow activity rather than edits.
//   - Service accounts.
//   - Namespaces other than the user's current org when a user in several orgs
//     is updated or deleted (Grafana Cloud has one org per stack).
//   - Cascades: memberships removed with a deleted team, user, or org
//     membership, and everything removed with a deleted org.
//
// Some changes may be announced without changing anything, for example setting
// a team member to the permission they already hold. Consumers re-fetch, so a
// spurious MODIFIED is harmless.
package legacywatch

import (
	"context"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	"google.golang.org/protobuf/proto"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/bus"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/resourcewatch"
)

const (
	Added    = resourcepb.WatchNotification_ADDED
	Modified = resourcepb.WatchNotification_MODIFIED
	Deleted  = resourcepb.WatchNotification_DELETED
)

// Bus is the subset of infra/nats.Publisher used here. Declaring it locally keeps
// the user and team services that depend on this package from linking the NATS
// client and embedded server.
type Bus interface {
	Enabled() bool
	Publish(ctx context.Context, subject string, data []byte) error
}

// Publisher is nil-safe: a nil *Publisher, or one whose bus is disabled, drops
// every notification, so writers can call it unconditionally.
//
// Publishing is a best-effort side effect of a committed write: a failure is
// logged and never fails the write. Delivery is at-most-once, so consumers must
// still re-list to recover anything missed.
type Publisher struct {
	bus Bus
	// namespace names the namespace of an org's resources. It receives the ctx of
	// the write, or of the in-process bus dispatch for a deferred notification.
	namespace func(ctx context.Context, orgID int64) string
}

// LegacyWatchNotification is a change to announce once the SQL transaction that makes it
// commits. A writer that runs inside a caller's xorm transaction, and so cannot
// publish itself, queues it with db.Session.PublishAfterCommit; the Publisher
// receives it from the in-process bus after the commit. Its name is the bus key.
type LegacyWatchNotification struct {
	Type            resourcepb.WatchNotification_Type
	Resource        schema.GroupResource
	OrgID           int64
	Name            string
	ResourceVersion int64
}

func ProvidePublisher(cfg *setting.Cfg, nats Bus, events bus.Bus) *Publisher {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagGrafanaPublishLegacySQLEvents, false, openfeature.EvaluationContextFromContext(ctx)) {
		return nil
	}
	p := NewPublisher(nats, request.GetNamespaceMapper(cfg))
	p.RegisterListener(events)
	return p
}

// ProvideDisabledPublisher provides the nil Publisher, which announces nothing,
// for wire graphs that must not construct the NATS bus.
func ProvideDisabledPublisher() *Publisher {
	return nil
}

func (p *Publisher) onNotification(ctx context.Context, n *LegacyWatchNotification) error {
	// Runs after the SQL transaction has committed, so it must never panic: a nil
	// or disabled transport drops the notification, as Publish does.
	if !p.Enabled() {
		return nil
	}
	p.publish(ctx, n.Type, n.Resource, n.OrgID, n.Name, n.ResourceVersion)
	return nil
}

func NewPublisher(bus Bus, namespace request.NamespaceMapper) *Publisher {
	return &Publisher{bus: bus, namespace: func(_ context.Context, orgID int64) string { return namespace(orgID) }}
}

// NewContextPublisher is a Publisher for a multi-tenant process that serves many
// stacks from one set of connections: the namespace is the one on the ctx of the
// write (or of the bus dispatch) rather than derived from the org ID. A write
// with no namespace on its ctx is dropped with a warning.
func NewContextPublisher(bus Bus) *Publisher {
	return &Publisher{bus: bus, namespace: func(ctx context.Context, _ int64) string {
		return k8srequest.NamespaceValue(ctx)
	}}
}

// RegisterListener makes p publish the LegacyWatchNotifications that writers queue
// on events with db.Session.PublishAfterCommit. Register before events dispatches.
func (p *Publisher) RegisterListener(events bus.Bus) {
	if p == nil {
		return
	}
	events.AddEventListener(p.onNotification)
}

// Enabled reports whether Publish can deliver, so a writer can skip work (e.g. a
// lookup of the name) that only a notification needs.
func (p *Publisher) Enabled() bool {
	return p != nil && p.bus != nil && p.bus.Enabled()
}

// Publish announces a change to the named resource in the org's namespace.
// resourceVersion is the row's updated time in milliseconds, or 0 when the
// caller does not have it; consumers re-fetch the object, so it is advisory.
//
// Call it after the write. When ctx carries a transaction the writer joined
// (e.g. SCIM calling the user service inside InTransaction), the write is not
// committed yet: the notification is queued on that transaction instead, so it
// is published once the outermost transaction commits and dropped on rollback.
func (p *Publisher) Publish(ctx context.Context, typ resourcepb.WatchNotification_Type, gr schema.GroupResource, orgID int64, name string, resourceVersion int64) {
	if !p.Enabled() || name == "" {
		return
	}
	if sess, ok := ctx.Value(sqlstore.ContextSessionKey{}).(*sqlstore.DBSession); ok && sess != nil {
		sess.PublishAfterCommit(&LegacyWatchNotification{
			Type:            typ,
			Resource:        gr,
			OrgID:           orgID,
			Name:            name,
			ResourceVersion: resourceVersion,
		})
		return
	}
	p.publish(ctx, typ, gr, orgID, name, resourceVersion)
}

func (p *Publisher) publish(ctx context.Context, typ resourcepb.WatchNotification_Type, gr schema.GroupResource, orgID int64, name string, resourceVersion int64) {
	namespace := p.namespace(ctx, orgID)
	if namespace == "" {
		logging.FromContext(ctx).Warn("dropping legacy watch notification: no namespace", "resource", gr.String(), "name", name)
		return
	}
	subject := resourcewatch.LegacySubject(gr.WithVersion(""), namespace)
	payload, err := proto.Marshal(&resourcepb.WatchNotification{
		Type:            typ,
		Group:           gr.Group,
		Resource:        gr.Resource,
		Namespace:       namespace,
		Name:            name,
		ResourceVersion: resourceVersion,
	})
	if err != nil {
		logging.FromContext(ctx).Warn("failed to marshal legacy watch notification", "subject", subject, "error", err)
		return
	}

	// The write has committed, so announce it even if the request that made it
	// has since been cancelled.
	if err := p.bus.Publish(context.WithoutCancel(ctx), subject, payload); err != nil {
		logging.FromContext(ctx).Warn("failed to publish legacy watch notification", "subject", subject, "name", name, "error", err)
	}
}
