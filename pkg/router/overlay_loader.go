package router

import (
	"cmp"
	"context"
	"slices"
	"sync/atomic"

	"github.com/grafana/dskit/services"

	"github.com/grafana/grafana-app-sdk/logging"
)

// overlayLoader serves the groups of over on top of base: over wins a shared
// group. It is a service so that over's poll loops, if it has any, run with
// the router.
//
// It reports over's sources as its own (loaderStatus, loaderDurations), so the
// router exports their poll metrics and lists them on the status page. A base
// group that over takes is reported as shadowed.
type overlayLoader struct {
	*services.BasicService
	base RoutesLoader
	over overlaySource

	// shadowed are the base groups the latest load served from over instead.
	shadowed atomic.Pointer[[]shadowedGroup]
}

// overlaySource is what an overlayLoader serves over its base: a sources
// loader, or a fixed set of backends (staticBackends). A source that is a
// service runs with the overlay.
type overlaySource interface {
	RoutesLoader
	loaderStatus
	loaderDurations
}

var (
	_ loaderStatus    = (*overlayLoader)(nil)
	_ loaderDurations = (*overlayLoader)(nil)

	_ overlaySource = (*sourcesLoader)(nil)
	_ overlaySource = staticBackends(nil)
)

// NewOverlayLoader serves the groups of over's sources on top of base's, such
// as APIs that services outside this Grafana server serve. A group
// both serve is over's, and its backend serves only the versions it lists: the
// embedded API server keeps serving the others (remote_versions.go). Until
// over's sources first poll, or while they fail, base serves alone.
func NewOverlayLoader(base RoutesLoader, over SourcesLoaderOptions) RoutesLoader {
	return newOverlayLoader(base, newSourcesLoader(over))
}

// NewStaticOverlayLoader serves over on top of base's groups, as
// NewOverlayLoader does, for backends known up front, such as those built with
// NewAggregateBackend. Nothing polls them: they serve from the first load and
// never change.
func NewStaticOverlayLoader(base RoutesLoader, over []Backend) RoutesLoader {
	return newOverlayLoader(base, staticBackends(slices.Clone(over)))
}

func newOverlayLoader(base RoutesLoader, over overlaySource) *overlayLoader {
	l := &overlayLoader{base: base, over: over}
	// The router starts a loader that is a service, but base may be one too.
	l.BasicService = services.NewIdleService(l.starting, l.stopping).WithName("overlay-routes-loader")
	return l
}

func (l *overlayLoader) starting(ctx context.Context) error {
	if err := startIfService(ctx, l.base); err != nil {
		return err
	}
	return startIfService(ctx, l.over)
}

func (l *overlayLoader) stopping(error) error {
	err := stopIfService(l.over)
	if baseErr := stopIfService(l.base); err == nil {
		err = baseErr
	}
	return err
}

func startIfService(ctx context.Context, loader RoutesLoader) error {
	if svc, ok := loader.(services.Service); ok {
		return services.StartAndAwaitRunning(ctx, svc)
	}
	return nil
}

func stopIfService(loader RoutesLoader) error {
	if svc, ok := loader.(services.Service); ok {
		return services.StopAndAwaitTerminated(context.Background(), svc)
	}
	return nil
}

func (l *overlayLoader) Load(ctx context.Context) ([]Backend, error) {
	backends, err := l.base.Load(ctx)
	if err != nil {
		return nil, err
	}
	remote, err := l.over.Load(ctx)
	if err != nil {
		// Until over's sources first poll, or when they fail, base groups keep
		// serving; the next poll's Notify brings over's groups in.
		logging.FromContext(ctx).Warn("router: overlay groups not loaded", "err", err)
		l.shadowed.Store(nil)
		return backends, nil
	}
	l.shadowed.Store(overlaidGroups(backends, remote))
	// Marked, so the embedded server keeps the versions they don't serve; see
	// remote_versions.go.
	for _, b := range remote {
		backends = append(backends, markRemoteService(b))
	}
	return backends, nil
}

// overlaidGroups returns the groups of base that over also serves, and so
// takes over, sorted by group.
func overlaidGroups(base, over []Backend) *[]shadowedGroup {
	bySource := make(map[string]string, len(base))
	for _, b := range base {
		bySource[b.Group().Name] = b.Source()
	}
	var shadowed []shadowedGroup
	for _, b := range over {
		if source, ok := bySource[b.Group().Name]; ok {
			shadowed = append(shadowed, shadowedGroup{Group: b.Group().Name, Source: source, By: b.Source()})
		}
	}
	slices.SortFunc(shadowed, func(a, b shadowedGroup) int { return cmp.Compare(a.Group, b.Group) })
	return &shadowed
}

func (l *overlayLoader) sourceStatuses() []sourceStatus { return l.over.sourceStatuses() }
func (l *overlayLoader) counters() []LoaderCounter      { return l.over.counters() }
func (l *overlayLoader) durations() []LoaderDuration    { return l.over.durations() }

func (l *overlayLoader) shadowedGroups() []shadowedGroup {
	out := slices.Clone(l.over.shadowedGroups())
	if own := l.shadowed.Load(); own != nil {
		out = append(out, *own...)
	}
	return out
}

// Notify wakes on either loader. Each only coalesces, so so does the merge.
func (l *overlayLoader) Notify(ctx context.Context) (<-chan struct{}, error) {
	a, err := l.base.Notify(ctx)
	if err != nil {
		return nil, err
	}
	b, err := l.over.Notify(ctx)
	if err != nil {
		return nil, err
	}
	out := make(chan struct{}, 1)
	go func() {
		for a != nil || b != nil {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-a:
				if !ok {
					a = nil
					continue
				}
			case _, ok := <-b:
				if !ok {
					b = nil
					continue
				}
			}
			select {
			case out <- struct{}{}:
			default:
			}
		}
	}()
	return out, nil
}

// staticBackends is an overlay source whose backends never change, so it
// never notifies and has no polls to report.
type staticBackends []Backend

func (s staticBackends) Load(context.Context) ([]Backend, error) { return slices.Clone(s), nil }

// Notify returns a channel that never fires: a nil channel blocks forever.
func (staticBackends) Notify(context.Context) (<-chan struct{}, error) { return nil, nil }

func (staticBackends) sourceStatuses() []sourceStatus  { return nil }
func (staticBackends) shadowedGroups() []shadowedGroup { return nil }
func (staticBackends) counters() []LoaderCounter       { return nil }
func (staticBackends) durations() []LoaderDuration     { return nil }
