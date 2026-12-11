package router

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/grafana/dskit/services"
	"golang.org/x/sync/errgroup"

	"github.com/grafana/grafana-app-sdk/logging"
)

// SourcesLoaderOptions configures NewSourcesLoader.
type SourcesLoaderOptions struct {
	// Name is the loader's dskit service name.
	Name string
	// Sources are polled for backends, highest priority first: a source's
	// group overrides the same group from every later one.
	Sources []*PolledSource
	// Fallback, when set, is polled after Sources, which all override it,
	// and serves the groups no backend does. Optional.
	Fallback Fallback
	// MergeSteps change the merged backends, by group, in order.
	MergeSteps []MergeStep
}

// Fallback is the lowest-priority source of a sources loader. It serves the
// groups no other source does (see UnregisteredGroupHandler), and reports its
// own counters and durations.
type Fallback interface {
	http.Handler
	// PolledSource is the fallback's poll loop. The loader marks it as a
	// fallback: a group it loses is not shadowed, it has nothing to wait for
	// at startup once its first poll fails, and its poll error fails only a
	// load that finds no group.
	PolledSource() *PolledSource
	// LoaderCounters and LoaderDurations must report the same set every time,
	// since their metrics are described from the first call.
	LoaderCounters() []LoaderCounter
	LoaderDurations() []LoaderDuration
}

// MergeStep changes the backends a load merged from every source, by group.
type MergeStep func(backends map[string]Backend)

// NewSourcesLoader returns a RoutesLoader and dskit service that polls each
// source and merges their backends by group, in priority order.
func NewSourcesLoader(opts SourcesLoaderOptions) RoutesLoader {
	return newSourcesLoader(opts)
}

// sourcesLoader is a RoutesLoader and a dskit service. It merges its polled
// sources by group (see SourcesLoaderOptions for their priority).
type sourcesLoader struct {
	*services.BasicService

	dirty chan struct{} // buffered 1; pure coalescing wake signal, no payload

	// sources are polled for backends, highest priority first, the fallback
	// last.
	sources []*PolledSource

	mergeSteps []MergeStep

	fallback Fallback

	shadowed atomic.Pointer[[]shadowedGroup]

	// startedAt is set when the service starts, so construction of the rest
	// of the server cannot consume the sources' first-poll grace period.
	startedAt atomic.Pointer[time.Time]
}

// firstPollGrace is how long, from startup, the loader waits for a source's
// first successful poll before it serves without it. A source that is down
// at startup must not hold the router out of its load balancer for good, and
// its groups join once it answers.
const firstPollGrace = 30 * time.Second

func newSourcesLoader(opts SourcesLoaderOptions) *sourcesLoader {
	l := &sourcesLoader{
		dirty:      make(chan struct{}, 1),
		mergeSteps: opts.MergeSteps,
		fallback:   opts.Fallback,
	}
	for _, source := range opts.Sources {
		if source != nil {
			l.sources = append(l.sources, source)
		}
	}
	if opts.Fallback != nil {
		source := opts.Fallback.PolledSource()
		source.fallback = true
		l.sources = append(l.sources, source)
	}
	l.BasicService = services.NewBasicService(l.starting, l.running, l.stopping).WithName(cmp.Or(opts.Name, "sources-routes-loader"))
	return l
}

func (l *sourcesLoader) starting(context.Context) error {
	now := time.Now()
	l.startedAt.Store(&now)
	return nil
}

// running drives the poll loops until ctx is cancelled. If any
// fails, the service fails, rather than serving a routing table that has
// silently stopped updating.
func (l *sourcesLoader) running(ctx context.Context) error {
	g, gctx := errgroup.WithContext(ctx)
	for _, source := range l.sources {
		g.Go(func() error {
			source.run(gctx, l.dirty)
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}
	// An empty loader still remains available until shutdown.
	<-ctx.Done()
	return nil
}

// stopping tears down each source once every poll loop has stopped.
func (l *sourcesLoader) stopping(error) error {
	for _, source := range l.sources {
		source.teardown()
	}
	return nil
}

func (l *sourcesLoader) Notify(ctx context.Context) (<-chan struct{}, error) {
	// TODO: don't apply the change until we have verified that the config passes checks
	return l.dirty, nil // the poll loops push to this channel
}

// errFirstPollPending keeps the loader from serving while a source is still
// waiting for its first success within the startup grace period.
var errFirstPollPending = errors.New("router: waiting for the first poll of")

func (l *sourcesLoader) Load(ctx context.Context) ([]Backend, error) {
	// Until every source has polled successfully, the snapshots of those that
	// haven't are empty. Serving then would report ready with their groups
	// missing, and a pod that started while an operator restarted would send
	// their requests to the fallback. So wait for a first success, but not
	// past firstPollGrace, and not for the fallback source: every other
	// source overrides it, so it has nothing to wait for once its first poll
	// has failed.
	var pending []string
	startedAt := l.startedAt.Load()
	inGrace := startedAt == nil || time.Since(*startedAt) < firstPollGrace
	for _, source := range l.sources {
		status := source.status.status(source.source)
		switch {
		case status.Successes > 0:
		case source.fallback && status.Failures > 0:
		case !inGrace:
		default:
			pending = append(pending, status.Source)
		}
	}
	if len(pending) > 0 {
		return nil, fmt.Errorf("%w: %s", errFirstPollPending, strings.Join(pending, ", "))
	}

	lookup := make(map[string]Backend)
	fromFallback := make(map[string]bool)
	var fallbackErr error
	var shadowed []shadowedGroup
	// Lowest priority first, so each source overrides the ones before it.
	// Overriding a fallback source is the expected migration path, not a
	// conflict, so it is not recorded.
	for _, source := range slices.Backward(l.sources) {
		snapshot := source.current()
		if source.fallback && snapshot.err != nil {
			fallbackErr = fmt.Errorf("%s discovery: %w", source.source, snapshot.err)
		}
		for _, b := range snapshot.backends {
			group := b.Group().Name
			if previous, ok := lookup[group]; ok && !fromFallback[group] {
				shadowed = append(shadowed, shadowedGroup{Group: group, Source: previous.Source(), By: b.Source()})
			}
			lookup[group] = b
			fromFallback[group] = source.fallback
		}
	}
	l.recordShadowed(ctx, shadowed)

	for _, step := range l.mergeSteps {
		step(lookup)
	}

	if len(lookup) == 0 && fallbackErr != nil {
		return nil, fallbackErr
	}

	backends := slices.Collect(maps.Values(lookup))
	slices.SortFunc(backends, func(a Backend, b Backend) int {
		return cmp.Compare(a.Group().Name, b.Group().Name)
	})

	return backends, nil
}

// recordShadowed stores the groups shadowed in the latest load, and logs
// when that set changes so a new conflict is visible without flooding the log.
func (l *sourcesLoader) recordShadowed(ctx context.Context, shadowed []shadowedGroup) {
	slices.SortFunc(shadowed, func(a, b shadowedGroup) int {
		return cmp.Or(cmp.Compare(a.Group, b.Group), cmp.Compare(a.Source, b.Source))
	})
	if previous := l.shadowed.Swap(&shadowed); previous == nil || !slices.Equal(*previous, shadowed) {
		for _, s := range shadowed {
			logging.FromContext(ctx).Warn("router: group offered by more than one source", "group", s.Group, "source", s.Source, "servedBy", s.By)
		}
	}
}

func (l *sourcesLoader) shadowedGroups() []shadowedGroup {
	if shadowed := l.shadowed.Load(); shadowed != nil {
		return *shadowed
	}
	return nil
}

func (l *sourcesLoader) counters() []LoaderCounter {
	if l.fallback == nil {
		return nil
	}
	return l.fallback.LoaderCounters()
}

func (l *sourcesLoader) durations() []LoaderDuration {
	if l.fallback == nil {
		return nil
	}
	return l.fallback.LoaderDurations()
}

func (l *sourcesLoader) sourceStatuses() []sourceStatus {
	statuses := make([]sourceStatus, 0, len(l.sources))
	for _, source := range l.sources {
		statuses = append(statuses, source.status.status(source.source))
	}
	return statuses
}

// UnregisteredGroupHandler implements [unregisteredGroupLoader]: the fallback
// serves the groups no other source does.
func (l *sourcesLoader) UnregisteredGroupHandler() http.Handler {
	if l.fallback == nil {
		return nil
	}
	return l.fallback
}
