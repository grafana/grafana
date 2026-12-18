package sql

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"

	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/sql/sqltemplate"
)

var (
	// Validation errors.
	errHistoryPollRequired    = fmt.Errorf("historyPoll is required")
	errListLatestRVsRequired  = fmt.Errorf("listLatestRVs is required")
	errBulkLockRequired       = fmt.Errorf("bulkLock is required")
	errLogRequired            = fmt.Errorf("log is required")
	errInvalidWatchBufferSize = fmt.Errorf("watchBufferSize must be greater than 0")
	errInvalidPollingInterval = fmt.Errorf("pollingInterval must be greater than 0")
	errDoneRequired           = fmt.Errorf("done is required")
	errDialectRequired        = fmt.Errorf("dialect is required")

	errPollerStopped = fmt.Errorf("poller stopped")
)

const defaultPollPageSize = 1000

// pollingNotifier is a notifier that polls the database for new events.
type pollingNotifier struct {
	dialect         sqltemplate.Dialect
	pollingInterval time.Duration
	watchBufferSize int
	pollPageSize    int

	log            logging.Logger
	storageMetrics *resource.StorageMetrics

	bulkLock      *bulkLock
	listLatestRVs func(ctx context.Context) (groupResourceRV, error)
	historyPoll   func(ctx context.Context, grp string, res string, since int64, limit int) ([]*historyPollResponse, error)

	done <-chan struct{}
}

type pollingNotifierConfig struct {
	dialect         sqltemplate.Dialect
	pollingInterval time.Duration
	watchBufferSize int
	pollPageSize    int

	log            logging.Logger
	storageMetrics *resource.StorageMetrics

	bulkLock      *bulkLock
	listLatestRVs func(ctx context.Context) (groupResourceRV, error)
	historyPoll   func(ctx context.Context, grp string, res string, since int64, limit int) ([]*historyPollResponse, error)

	done <-chan struct{}
}

func (cfg *pollingNotifierConfig) validate() error {
	if cfg.historyPoll == nil {
		return errHistoryPollRequired
	}
	if cfg.listLatestRVs == nil {
		return errListLatestRVsRequired
	}
	if cfg.bulkLock == nil {
		return errBulkLockRequired
	}
	if cfg.log == nil {
		return errLogRequired
	}
	if cfg.watchBufferSize <= 0 {
		return errInvalidWatchBufferSize
	}
	if cfg.pollingInterval <= 0 {
		return errInvalidPollingInterval
	}
	if cfg.done == nil {
		return errDoneRequired
	}
	if cfg.dialect == nil {
		return errDialectRequired
	}
	return nil
}

func newPollingNotifier(cfg *pollingNotifierConfig) (*pollingNotifier, error) {
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid polling notifier config: %w", err)
	}
	// Recording sites should not have to check for nil.
	storageMetrics := cfg.storageMetrics
	if storageMetrics == nil {
		storageMetrics = resource.ProvideStorageMetrics(nil)
	}
	pollPageSize := cfg.pollPageSize
	if pollPageSize <= 0 {
		pollPageSize = defaultPollPageSize
	}
	return &pollingNotifier{
		dialect:         cfg.dialect,
		pollingInterval: cfg.pollingInterval,
		watchBufferSize: cfg.watchBufferSize,
		pollPageSize:    pollPageSize,
		log:             cfg.log,
		bulkLock:        cfg.bulkLock,
		listLatestRVs:   cfg.listLatestRVs,
		historyPoll:     cfg.historyPoll,
		done:            cfg.done,
		storageMetrics:  storageMetrics,
	}, nil
}

func (p *pollingNotifier) notify(ctx context.Context) (<-chan *resource.WrittenEvent, error) {
	since, err := p.listLatestRVs(ctx)
	if err != nil {
		return nil, fmt.Errorf("watch, get latest resource version: %w", err)
	}
	stream := make(chan *resource.WrittenEvent, p.watchBufferSize)
	go p.poller(ctx, since, stream)
	return stream, nil
}

// since holds the newest delivered history RV per collection, polledAt the
// resource_version table value at its last successful poll. The table holds
// one past the newest history RV, so it is compared with polledAt, not since.
func (p *pollingNotifier) poller(ctx context.Context, since groupResourceRV, stream chan<- *resource.WrittenEvent) {
	t := time.NewTicker(p.pollingInterval)
	defer close(stream)
	defer t.Stop()

	polledAt := groupResourceRV{}
	// Collections whose last poll stopped at the latest RV with rows left.
	pending := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.done:
			return
		case <-t.C:
			ctx, span := tracer.Start(ctx, "sql.pollingNotifier.poller")
			// List the latest RVs to see if any of those are not have been seen before.
			grv, err := p.listLatestRVs(ctx)
			if err != nil {
				p.log.Error("poller get latest resource version", "err", err)
				t.Reset(p.pollingInterval)
				span.End()
				continue
			}
			for group, items := range grv {
				for resource, latestRV := range items {
					// If we haven't seen this resource before, we start from 0.
					if _, ok := since[group]; !ok {
						since[group] = make(map[string]int64)
					}
					if _, ok := since[group][resource]; !ok {
						since[group][resource] = 0
					}
					if _, ok := polledAt[group]; !ok {
						polledAt[group] = make(map[string]int64)
					}

					// We don't need to poll if the RV hasn't changed.
					pendingKey := group + "/" + resource
					if !pending[pendingKey] && (since[group][resource] >= latestRV || polledAt[group][resource] == latestRV) {
						continue
					}

					// Poll for new events since the last known RV.
					next, more, err := p.poll(ctx, group, resource, since[group][resource], latestRV, stream)
					if more {
						pending[pendingKey] = true
					} else {
						delete(pending, pendingKey)
					}
					if next > since[group][resource] {
						since[group][resource] = next
					}
					if errors.Is(err, errPollerStopped) || (err != nil && p.stopped(ctx)) {
						span.End()
						return
					}
					if err != nil {
						p.log.Error("polling for resource", "err", err)
						t.Reset(p.pollingInterval)
						continue
					}
					// Every commit moves the table value, so an unchanged one
					// means nothing new became visible since this poll.
					polledAt[group][resource] = latestRV
				}
			}

			t.Reset(p.pollingInterval)
			span.End()
		}
	}
}

// poll sends the events of a collection after since, one bounded page at a
// time, and returns the RV up to which every RV group has been sent, which is
// since when nothing was sent. It stops paging once until is reached, so a
// collection that keeps being written to cannot starve the others, and then
// reports more, because rows past until may not have moved the latest RV
// (e.g. a bulk import whose RV bump failed). It returns errPollerStopped if
// the poller is stopped while sending, even when the stream is full.
func (p *pollingNotifier) poll(ctx context.Context, grp string, res string, since int64, until int64, stream chan<- *resource.WrittenEvent) (int64, bool, error) {
	ctx, span := tracer.Start(ctx, "sql.pollingNotifier.poll")
	defer span.End()

	limit := p.pollPageSize
	for {
		start := time.Now()
		records, err := p.historyPoll(ctx, grp, res, since, limit)
		if err != nil {
			return since, true, fmt.Errorf("poll history: %w", err)
		}
		p.storageMetrics.PollerLatency.Observe(time.Since(start).Seconds())

		full := len(records) >= limit
		if full {
			// Rows sharing the page's last RV may continue on the next page,
			// so they are left for it rather than advancing past them.
			lastRV := records[len(records)-1].ResourceVersion
			n := len(records)
			for n > 0 && records[n-1].ResourceVersion == lastRV {
				n--
			}
			if n == 0 {
				limit *= 2
				continue
			}
			records = records[:n]
			limit = p.pollPageSize
		}

		// Send one RV group at a time, validating it first, so a bad row
		// neither interrupts a partly sent group nor holds back the groups
		// before it.
		for i := 0; i < len(records); {
			rv := records[i].ResourceVersion
			j := i
			for j < len(records) && records[j].ResourceVersion == rv {
				j++
			}
			group := records[i:j]
			for _, rec := range group {
				if rec.Key.Group == "" || rec.Key.Resource == "" || rec.Key.Name == "" {
					return since, true, fmt.Errorf("missing key in response")
				}
			}
			for _, rec := range group {
				if err := p.sendEvent(ctx, stream, rec); err != nil {
					return since, true, err
				}
			}
			since = rv
			i = j
		}
		if !full || since >= until {
			return since, full, nil
		}
	}
}

func (p *pollingNotifier) sendEvent(ctx context.Context, stream chan<- *resource.WrittenEvent, rec *historyPollResponse) error {
	prevRV := rec.PreviousRV
	if prevRV == nil {
		prevRV = new(int64)
	}
	event := &resource.WrittenEvent{
		Value: rec.Value,
		Key: &resourcepb.ResourceKey{
			Namespace: rec.Key.Namespace,
			Group:     rec.Key.Group,
			Resource:  rec.Key.Resource,
			Name:      rec.Key.Name,
		},
		Type:            resourcepb.WatchEvent_Type(rec.Action),
		PreviousRV:      *prevRV,
		Folder:          rec.Folder,
		ResourceVersion: rec.ResourceVersion,
		// Timestamp:  , // TODO: add timestamp
	}
	// A ready stream would otherwise win the select at random after a stop.
	if p.stopped(ctx) {
		return errPollerStopped
	}
	select {
	case stream <- event:
	case <-ctx.Done():
		return errPollerStopped
	case <-p.done:
		return errPollerStopped
	}
	p.log.Debug("poller sent event to stream",
		"namespace", rec.Key.Namespace,
		"group", rec.Key.Group,
		"resource", rec.Key.Resource,
		"name", rec.Key.Name,
		"action", rec.Action,
		"rv", rec.ResourceVersion)
	return nil
}

func (p *pollingNotifier) stopped(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return true
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *pollingNotifier) send(_ context.Context, _ *resource.WrittenEvent) {
	// No-op for polling strategy - changes are detected via polling.
}

func (p *pollingNotifier) close() {
	// No-op for polling strategy.
}
