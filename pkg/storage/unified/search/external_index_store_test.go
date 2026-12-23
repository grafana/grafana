package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/grafana/dskit/backoff"
	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"k8s.io/apimachinery/pkg/runtime/schema"

	dashboardapp "github.com/grafana/grafana/apps/dashboard/pkg/apis"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/resourcewatch"
	"github.com/grafana/grafana/pkg/storage/unified/search/builders"
	"github.com/grafana/grafana/pkg/storage/unified/search/enginepb"
)

func TestReadExternalIndexState(t *testing.T) {
	store := newTestBadgerKV(t)
	key := resource.NamespacedResource{Namespace: "stacks-123", Group: dashboardGroup, Resource: dashboardResource}
	read := func() (*externalIndexState, error) {
		return readExternalIndexState(t.Context(), store, key)
	}
	got, err := read()
	require.NoError(t, err)
	require.Nil(t, got)

	previous := &publishedExternalIndex{Generation: "first", SchemaRevision: "revision", BuildResourceVersion: 15}
	active := &publishedExternalIndex{Generation: "active", SchemaRevision: "revision", BuildResourceVersion: 30}
	saveExternalIndexState(t, store, key, 9, previous)
	saveExternalIndexState(t, store, key, 10, active)
	other := key
	other.Namespace += "4"
	saveExternalIndexState(t, store, other, 11, previous)
	got, err = read()
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, active, got.Active)

	saveExternalIndexState(t, store, key, 11, &publishedExternalIndex{Generation: "missing-schema"})
	_, err = read()
	require.ErrorContains(t, err, "incomplete active external search index")

	saveExternalIndexState(t, store, key, 12, &publishedExternalIndex{Generation: "negative-rv", SchemaRevision: "revision", BuildResourceVersion: -1})
	_, err = read()
	require.ErrorContains(t, err, "negative build resource version")
}

func TestReplicasSearchPublishedExternalIndexWithoutWriting(t *testing.T) {
	ctx, runner, _, query := newMemoryPostRankSearch(t)
	key := runner.key
	registry := resource.NewSearchFieldsRegistry(nil, nil, nil)
	_, revision, _ := registry.ForKey(key)
	scope := grpcTestScope(key)
	scope.Indexes[0].SchemaRevision = "previous-revision"
	scope.RequiredFeatures = []string{enginepb.FeatureIndexGenerations}
	docKey := &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: "allowed"}
	engine := &grpcTestEngine{scope: scope, docs: map[string]*enginepb.DocumentWrite{
		docKey.Name: {Key: docKey, Action: &enginepb.DocumentWrite_Upsert{Upsert: &enginepb.SearchDocument{
			Title: "Shared dashboard", ResourceVersion: 10, Folder: "team",
		}}},
	}}
	store := newTestBadgerKV(t)
	metrics := resource.ProvideIndexMetrics(nil)
	newReplica := func() *routedSearchBackend {
		return &routedSearchBackend{
			engine:   newQueryTestClient(t, engine),
			registry: registry,
			metrics:  metrics,
			enabled:  func(string) bool { return true },
		}
	}
	first := newReplica()
	unpublished, err := first.RemoteBackendForSearch(ctx, store, key, query)
	require.ErrorIs(t, err, resource.ErrExternalSearchIndexPending)
	require.Nil(t, unpublished)

	saveExternalIndexState(t, store, key, 1, nil)
	building, err := first.RemoteBackendForSearch(ctx, store, key, query)
	require.ErrorIs(t, err, resource.ErrExternalSearchIndexPending)
	require.Nil(t, building)

	active := &publishedExternalIndex{
		Generation:           scope.Indexes[0].Generation,
		SchemaRevision:       scope.Indexes[0].SchemaRevision,
		BuildResourceVersion: 30,
	}
	saveExternalIndexState(t, store, key, 2, active)
	query.Options = &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}}
	query.Query, query.Fields = "Shared", []string{"title", "rv"}
	read := func(replica *routedSearchBackend, wantRV int64) {
		t.Helper()
		selected, err := replica.RemoteBackendForSearch(ctx, store, key, query)
		require.NoError(t, err)
		idx := selected.GetIndex(key)
		require.NotNil(t, idx, "a replica must open the published generation without a build")
		rv, err := idx.UpdateIndex(ctx)
		require.NoError(t, err)
		require.Equal(t, wantRV, rv)
		_, err = selected.BuildIndex(ctx, key, 0, "test", nil, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
		require.ErrorIs(t, err, errReadOnlyExternalIndex)
		require.ErrorIs(t, idx.BulkIndex(&resource.BulkIndexRequest{}), errReadOnlyExternalIndex)
		resp, err := idx.Search(ctx, verbAccessClient{}, query, nil, nil)
		require.NoError(t, err)
		require.Equal(t, wantRV, resp.ResourceVersion)
		require.Len(t, resp.Rows, 1)
		require.Equal(t, docKey.Name, resp.Rows[0].Key.Name)
	}
	read(first, 30)
	read(newReplica(), 30)

	// Starting a replacement carries the previous active generation forward.
	saveExternalIndexState(t, store, key, 3, active)
	read(first, 30)

	// The same replica reads the new generation on its next search.
	replacement := proto.CloneOf(scope)
	replacement.Indexes[0].Generation = "replacement"
	replacement.Indexes[0].SchemaRevision = revision
	engine.mu.Lock()
	engine.scope = replacement
	engine.mu.Unlock()
	saveExternalIndexState(t, store, key, 4, &publishedExternalIndex{
		Generation:           "replacement",
		SchemaRevision:       revision,
		BuildResourceVersion: 45,
	})
	read(first, 45)

	engine.mu.Lock()
	writes := len(engine.batchSizes)
	engine.mu.Unlock()
	require.Zero(t, writes)
}

func TestExternalIndexFollowsWritesThroughNATS(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	const namespace = "default"
	ctx = types.WithAuthInfo(ctx, &identity.StaticRequester{
		Type: types.TypeUser, Login: "publisher-test", UserID: 1, UserUID: "u1", Namespace: namespace, IsGrafanaAdmin: true,
	})
	key := externalDashboardKey(namespace)
	store := &externalIndexPublicationObserver{KV: newTestBadgerKV(t), published: make(chan struct{})}
	storage, storageServer, bus := newExternalIndexTestStorage(t, store)
	docKey := func(name string) *resourcepb.ResourceKey {
		return &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: name}
	}
	body := func(name, title, folder string) []byte {
		return fmt.Appendf(nil, `{"apiVersion":"dashboard.grafana.app/v1","kind":"Dashboard","metadata":{"name":%q,"namespace":%q,"annotations":{"grafana.app/folder":%q},"labels":{"team":"storage"}},"spec":{"title":%q}}`, name, namespace, folder, title)
	}
	create := func(name, title string) *resourcepb.CreateResponse {
		t.Helper()
		response, err := storageServer.Create(ctx, &resourcepb.CreateRequest{Key: docKey(name), Value: body(name, title, "")})
		require.NoError(t, err)
		return response
	}
	created := create("startup-dashboard", "Startup dashboard")
	built, resumeBuild := make(chan struct{}), make(chan struct{})
	queuedWrite, resumeQueuedWrite := make(chan struct{}), make(chan struct{})
	retryScan, resumeRetryScan := make(chan struct{}), make(chan struct{})
	writes := make(chan *enginepb.WriteDocumentsRequest, 8)
	var writeCount, scanCount atomic.Int64
	engine := &externalIndexTestEngine{afterWrite: func(ctx context.Context, req *enginepb.WriteDocumentsRequest) error {
		var started, resume chan struct{}
		switch writeCount.Add(1) {
		case 1:
			started, resume = built, resumeBuild
		case 2:
			started, resume = queuedWrite, resumeQueuedWrite
		}
		if started != nil {
			if err := waitForExternalIndexTestGate(ctx, started, resume); err != nil {
				return err
			}
		}
		select {
		case writes <- req:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}, beforeScan: func(ctx context.Context) error {
		if scanCount.Add(1) == 2 {
			return waitForExternalIndexTestGate(ctx, retryScan, resumeRetryScan)
		}
		return nil
	}}
	selectable, revisions, providers, err := resource.SearchFieldsForManifests(dashboardapp.LocalManifest().ManifestData)
	require.NoError(t, err)
	registry := resource.NewSearchFieldsRegistry(selectable, revisions, providers)
	var readsEnabled, failSnapshotBuild, failNextBuild, failMoveBuild atomic.Bool
	failSnapshotBuild.Store(true)
	snapshotBuildFailed, buildFailed := make(chan struct{}), make(chan struct{})
	builderSupplier := externalIndexTestBuilderSupplier{beforeBuild: func(key *resourcepb.ResourceKey) error {
		if key.Name == "startup-dashboard" {
			if failSnapshotBuild.CompareAndSwap(true, false) {
				close(snapshotBuildFailed)
				return status.Error(codes.Unavailable, "blob store temporarily unavailable")
			}
			if failMoveBuild.Load() {
				return status.Error(codes.Unavailable, "moved dashboard's blob is unavailable")
			}
		}
		if key.Name == "live-dashboard" && failNextBuild.CompareAndSwap(true, false) {
			close(buildFailed)
			return fmt.Errorf("error reading blob: %w", context.DeadlineExceeded)
		}
		return nil
	}}
	startReplica := func() resource.ResourceServer {
		t.Helper()
		backend := newExternalIndexTestReplica(t, engine)
		backend.enabled = func(key string) bool { return key == namespace && readsEnabled.Load() }
		backend.registry = registry
		backend.SearchBackend, err = NewBleveBackend(BleveOptions{Root: t.TempDir(), SearchFields: registry}, nil)
		require.NoError(t, err)
		srv, err := resource.NewUninitializedResourceServer(resource.ResourceServerOptions{
			Backend: storage,
			Search: resource.SearchOptions{
				Backend: backend, Resources: builderSupplier, InitMinCount: 10,
				SearchFields: registry,
			},
			AccessClient: types.FixedAccessClient(true),
		})
		require.NoError(t, err)
		require.NoError(t, srv.Init(ctx))
		t.Cleanup(func() { require.NoError(t, srv.Stop(context.WithoutCancel(t.Context()))) })
		return srv
	}
	first, second := startReplica(), startReplica()
	state, err := readExternalIndexState(ctx, store, key)
	require.NoError(t, err)
	require.Nil(t, state)
	query := func(title string) *resourcepb.ResourceSearchRequest {
		return &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}},
			Query:   title, Fields: []string{"title", "rv"}, Limit: 10, ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		}
	}
	readsEnabled.Store(true)
	requestCtx, stopRequest := context.WithCancel(context.WithValue(ctx, externalIndexWriterReadKey{}, true))
	resp, err := first.Search(requestCtx, query("Startup"))
	stopRequest()
	require.Nil(t, resp)
	require.Equal(t, codes.Unavailable, status.Code(err))
	wait := func(ch <-chan struct{}, action string) {
		t.Helper()
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %s", action)
		}
	}
	wait(snapshotBuildFailed, "transient blob store unavailability during snapshot")
	wait(built, "initial batch after retry")
	_, err = second.Search(ctx, query("Startup"))
	require.Equal(t, codes.Unavailable, status.Code(err))
	list, err := second.List(ctx, &resourcepb.ListRequest{Options: &resourcepb.ListOptions{
		Key:    query("").Options.Key,
		Labels: []*resourcepb.Requirement{{Key: "team", Operator: "=", Values: []string{"storage"}}},
	}})
	require.NoError(t, err, "LIST must work while external search still has no active generation")
	require.Len(t, list.Items, 1)
	require.Equal(t, created.ResourceVersion, list.Items[0].ResourceVersion)
	select {
	case subject := <-bus.subscribed:
		require.Equal(t, "us.watch.v1.dashboard.grafana.app.default.dashboards", subject)
	case <-ctx.Done():
		t.Fatal("the writer did not subscribe")
	}
	queued := create("queued-dashboard", "Queued dashboard")
	select {
	case <-bus.received:
	case <-ctx.Done():
		t.Fatal("the writer did not receive the write during its build")
	}
	store.skipNextBody.Store(true)
	close(resumeBuild)
	wait(queuedWrite, "queued write after a transient read failure")
	require.False(t, store.skipNextBody.Load(), "catch-up must have retried the missing body")
	state, err = readExternalIndexState(ctx, store, key)
	require.NoError(t, err)
	require.Nil(t, state.Active, "publication must wait for the queued write to finish")
	close(resumeQueuedWrite)
	wait(store.published, "first publication")
	state, err = readExternalIndexState(ctx, store, key)
	require.NoError(t, err)
	require.NotNil(t, state.Active)
	require.GreaterOrEqual(t, state.Active.BuildResourceVersion, created.ResourceVersion)
	check := func(title string, rv int64) {
		t.Helper()
		for _, server := range []resource.SearchServer{first, second} {
			resp, err := server.Search(ctx, query(title))
			require.NoError(t, err)
			if rv == 0 {
				require.Empty(t, resp.Rows)
			} else {
				require.Len(t, resp.Rows, 1)
				require.Equal(t, rv, resp.Rows[0].ResourceVersion)
			}
		}
	}
	waitWrite := func(name string) *enginepb.DocumentWrite {
		t.Helper()
		select {
		case req := <-writes:
			require.Equal(t, state.Active.Generation, req.IndexScope.Indexes[0].Generation)
			require.Len(t, req.Writes, 1)
			require.Equal(t, name, req.Writes[0].Key.Name)
			return req.Writes[0]
		case <-ctx.Done():
			t.Fatalf("timed out waiting for a write of %s", name)
			return nil
		}
	}
	waitWrite("startup-dashboard")
	waitWrite("queued-dashboard")
	check("Startup", created.ResourceVersion)
	check("Queued", queued.ResourceVersion)

	added := create("live-dashboard", "New dashboard")
	require.Equal(t, added.ResourceVersion, waitWrite("live-dashboard").GetUpsert().ResourceVersion)
	check("New", added.ResourceVersion)
	store.skipNextBody.Store(true)
	failNextBuild.Store(true)
	updated, err := storageServer.Update(ctx, &resourcepb.UpdateRequest{
		Key: docKey("live-dashboard"), Value: body("live-dashboard", "Renamed dashboard", ""), ResourceVersion: added.ResourceVersion,
	})
	require.NoError(t, err)
	wait(buildFailed, "transient blob read failure")
	upsert := waitWrite("live-dashboard").GetUpsert()
	require.False(t, store.skipNextBody.Load(), "the read must have encountered the missing body")
	require.NotNil(t, upsert, "neither a missing body nor a transient builder failure should remove the dashboard")
	require.Equal(t, updated.ResourceVersion, upsert.ResourceVersion, "the notification must be retried without another write")
	check("Renamed", updated.ResourceVersion)
	check("New", 0)

	late, err := proto.Marshal(&resourcepb.WatchNotification{
		Type: resourcepb.WatchNotification_DELETED, Namespace: key.Namespace, Group: key.Group, Resource: key.Resource,
		Name: "live-dashboard", ResourceVersion: added.ResourceVersion,
	})
	require.NoError(t, err)
	require.NoError(t, bus.Publish(ctx, "us.watch.v1.dashboard.grafana.app.default.dashboards", late))
	require.Equal(t, updated.ResourceVersion, waitWrite("live-dashboard").GetUpsert().ResourceVersion)

	_, err = storageServer.Delete(ctx, &resourcepb.DeleteRequest{Key: docKey("live-dashboard"), ResourceVersion: updated.ResourceVersion})
	require.NoError(t, err)
	require.NotNil(t, waitWrite("live-dashboard").GetDelete())
	check("Renamed", 0)

	failMoveBuild.Store(true)
	moved, err := storageServer.Update(ctx, &resourcepb.UpdateRequest{
		Key: docKey("startup-dashboard"), Value: body("startup-dashboard", "Startup dashboard", "private"), ResourceVersion: created.ResourceVersion,
	})
	require.NoError(t, err)
	require.NotNil(t, waitWrite("startup-dashboard").GetDelete(), "a dashboard whose new folder cannot be indexed must not keep its old hit")
	check("Startup", 0)
	failMoveBuild.Store(false)
	upsert = waitWrite("startup-dashboard").GetUpsert()
	require.NotNil(t, upsert, "recovery must not require another write or takeover")
	require.Equal(t, moved.ResourceVersion, upsert.ResourceVersion)
	require.Equal(t, "private", upsert.Folder)
	check("Startup", moved.ResourceVersion)

	unchanged := create("unchanged-dashboard", "Unchanged dashboard")
	waitWrite("unchanged-dashboard")
	bus.dropWrites.Store(true)
	missed := create("missed-dashboard", "Missed dashboard")
	renamed, err := storageServer.Update(ctx, &resourcepb.UpdateRequest{
		Key: docKey("startup-dashboard"), Value: body("startup-dashboard", "Repaired dashboard", "private"), ResourceVersion: moved.ResourceVersion,
	})
	require.NoError(t, err)
	_, err = storageServer.Delete(ctx, &resourcepb.DeleteRequest{Key: docKey("queued-dashboard"), ResourceVersion: queued.ResourceVersion})
	require.NoError(t, err)
	bus.dropWrites.Store(false)
	indexed, err := engine.index(&enginepb.IndexScope{Indexes: []*enginepb.IndexReference{{Generation: state.Active.Generation}}})
	require.NoError(t, err)
	// Simulate a restore that leaves a higher version in the index than in storage.
	indexed.mu.Lock()
	indexed.docs["startup-dashboard"].GetUpsert().ResourceVersion = renamed.ResourceVersion + 1
	indexed.mu.Unlock()
	check("Missed", 0)
	check("Startup", renamed.ResourceVersion+1)
	check("Queued", queued.ResourceVersion)
	bodyReads := store.bodyReads.Load()
	engine.failNextScan.Store(true)
	select {
	case onReconnect := <-bus.reconnected:
		onReconnect()
	case <-ctx.Done():
		t.Fatal("the writer did not register a reconnect callback")
	}
	wait(retryScan, "scan retry after the first scan failed")
	require.Empty(t, writes, "the incomplete scan must not apply any repairs")
	require.Equal(t, bodyReads, store.bodyReads.Load(), "the incomplete scan must not read any bodies")
	liveDuringScan := create("during-scan-dashboard", "During scan dashboard")
	require.NotNil(t, waitWrite("during-scan-dashboard").GetUpsert(), "live updates must not wait for the scan")
	check("During scan", liveDuringScan.ResourceVersion)
	bodyReads = store.bodyReads.Load()
	close(resumeRetryScan)
	select {
	case req := <-writes:
		require.Equal(t, state.Active.Generation, req.IndexScope.Indexes[0].Generation)
		require.Len(t, req.Writes, 3)
		require.Equal(t, "missed-dashboard", req.Writes[0].Key.Name)
		require.NotNil(t, req.Writes[0].GetUpsert())
		require.Equal(t, "queued-dashboard", req.Writes[1].Key.Name)
		require.NotNil(t, req.Writes[1].GetDelete())
		require.Equal(t, "startup-dashboard", req.Writes[2].Key.Name)
		require.NotNil(t, req.Writes[2].GetUpsert())
	case <-ctx.Done():
		t.Fatal("the writer did not retry the failed scan after reconnect")
	}
	require.False(t, engine.failNextScan.Load(), "repair must have recovered after the first scan failed")
	require.EqualValues(t, 2, store.bodyReads.Load()-bodyReads, "only the changed live resources need body reads")
	check("Missed", missed.ResourceVersion)
	check("Repaired", renamed.ResourceVersion)
	check("Startup", 0)
	check("Queued", 0)
	check("Unchanged", unchanged.ResourceVersion)
	count := 0
	engine.generations.Range(func(_, _ any) bool { count++; return true })
	require.Equal(t, 1, count)
}

func waitForExternalIndexTestGate(ctx context.Context, started, resume chan struct{}) error {
	close(started)
	select {
	case <-resume:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestExternalIndexRepairWaitsAfterCompletion(t *testing.T) {
	schedule := externalIndexRepairSchedule{requested: true, retryBackoff: backoff.New(t.Context(), backoff.Config{
		MinBackoff: externalIndexRetryInterval, MaxBackoff: time.Minute,
	})}
	started := time.Now()
	require.True(t, schedule.ready(started))
	schedule.requested = false
	finished := started.Add(time.Minute)
	schedule.finished(finished, false)
	schedule.requested = true
	require.False(t, schedule.ready(finished))
	require.True(t, schedule.ready(finished.Add(externalIndexRetryInterval)))
}

func TestExternalIndexCatchUpBoundsRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pending := map[string]struct{}{"unreadable": {}}
		var attempts int
		err := retryExternalIndexCatchUp(t.Context(), pending, func(_ context.Context, names []string) error {
			require.Equal(t, []string{"unreadable"}, names)
			attempts++
			return nil
		})
		require.ErrorContains(t, err, "could not apply all buffered resource updates")
		require.Equal(t, 2, attempts)
	})
}

func TestExternalIndexSelectionDoesNotClaimWriter(t *testing.T) {
	ctx, runner, _, query := newMemoryPostRankSearch(t)
	key := runner.key
	store := newTestBadgerKV(t)
	backend := newExternalIndexTestReplica(t, &externalIndexTestEngine{})
	listKey := &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}
	for _, opts := range []*resourcepb.ListOptions{
		{Key: listKey, Fields: []*resourcepb.Requirement{{Key: resource.SEARCH_SELECTABLE_FIELDS_PREFIX + "spec.title", Operator: "=", Values: []string{"dashboard"}}}},
		{Key: listKey, Labels: []*resourcepb.Requirement{{Key: "team", Operator: "=", Values: []string{"storage"}}}},
	} {
		list := &resourcepb.ResourceSearchRequest{
			Options: opts, Fields: []string{resource.SEARCH_FIELD_RV, resource.SEARCH_FIELD_FOLDER}, ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		}
		selected, err := backend.RemoteBackendForSearch(ctx, store, key, list)
		require.NoError(t, err)
		require.Nil(t, selected, "selector-based LIST must stay on the embedded backend")
		list.Query = "dashboard"
		_, err = backend.RemoteBackendForSearch(ctx, store, key, list)
		require.ErrorIs(t, err, resource.ErrExternalSearchIndexPending, "text search with selectors can still use the external index")
	}
	selected, err := backend.RemoteBackendForSearch(ctx, store, key, query)
	require.Nil(t, selected)
	require.ErrorIs(t, err, resource.ErrExternalSearchIndexPending)
	state, err := readExternalIndexState(ctx, store, key)
	require.NoError(t, err)
	require.Nil(t, state, "a search must not claim ownership")

	backend.enabled = func(string) bool { return false }
	require.NoError(t, backend.MaintainExternalIndex(ctx, nil, key, func(context.Context, resource.ResourceIndex) (int64, error) {
		t.Fatal("the writer must not build when external search is disabled")
		return 0, nil
	}, nil, nil))
	state, err = readExternalIndexState(ctx, store, key)
	require.NoError(t, err)
	require.Nil(t, state)
}

func TestExternalIndexWriterRenewsDuringBuildAndStopsAfterLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		key := externalDashboardKey("default")
		store := &externalIndexTestClock{KV: newTestBadgerKV(t)}
		store.now.Store(1_000)
		replica := newExternalIndexTestReplica(t, &externalIndexTestEngine{})
		writer, err := replica.acquireExternalIndexWriter(ctx, store, key)
		require.NoError(t, err)
		result := make(chan error, 1)
		go func() {
			result <- writer.withRenewal(ctx, func(ctx context.Context) error {
				<-ctx.Done()
				return ctx.Err()
			})
		}()
		synctest.Wait()
		interval := externalIndexWriterTTL / 3
		store.now.Add(interval.Milliseconds())
		time.Sleep(interval)
		synctest.Wait()
		state, err := readExternalIndexState(ctx, store, key)
		require.NoError(t, err)
		require.Equal(t, store.now.Load()+externalIndexWriterTTL.Milliseconds(), state.Writer.ExpiresAtMillis)

		store.now.Store(state.Writer.ExpiresAtMillis)
		time.Sleep(interval)
		require.ErrorIs(t, <-result, errExternalIndexWriterLost)
	})
}

func TestExternalIndexWriterRejectsPublicationAfterUncertainWrite(t *testing.T) {
	ctx := t.Context()
	key := externalDashboardKey("default")
	store := &externalIndexTestClock{KV: newTestBadgerKV(t)}
	store.now.Store(1_000)
	engine := &externalIndexTestEngine{}
	replica := newExternalIndexTestReplica(t, engine)
	first, err := replica.acquireExternalIndexWriter(ctx, store, key)
	require.NoError(t, err)
	buildExternalIndexTestGeneration(t, ctx, first, 30)
	require.NoError(t, first.publish(ctx))

	store.now.Add(externalIndexWriterTTL.Milliseconds())
	replacement, err := replica.acquireExternalIndexWriter(ctx, store, key)
	require.NoError(t, err)
	buildExternalIndexTestGeneration(t, ctx, replacement, 45)
	index := replacement.backend.index
	target, err := engine.index(index.scope)
	require.NoError(t, err)
	target.failAfterWrite.Store(true)
	doc := &resource.IndexableDocument{
		Key:   &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: "uncertain"},
		Title: "The adapter applies this before reporting a timeout", RV: 46,
	}
	err = index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{Action: resource.ActionIndex, Doc: doc}}})
	require.Equal(t, codes.DeadlineExceeded, status.Code(err))
	target.mu.Lock()
	applied := target.docs[doc.Key.Name].GetUpsert().GetResourceVersion()
	target.mu.Unlock()
	require.Equal(t, doc.RV, applied)
	require.ErrorIs(t, replacement.publish(ctx), errWriteOutcomeUnknown)
	state, err := readExternalIndexState(ctx, store, key)
	require.NoError(t, err)
	require.NotNil(t, state.Active)
	require.Equal(t, first.backend.index.scope.Indexes[0].Generation, state.Active.Generation)
	require.EqualValues(t, 30, state.Active.BuildResourceVersion)
}

func TestExternalIndexWriterKeepsLeaseAfterUncertainWrite(t *testing.T) {
	ctx := t.Context()
	key := externalDashboardKey("default")
	store := &externalIndexTestClock{KV: newTestBadgerKV(t)}
	store.now.Store(1_000)
	engine := &externalIndexTestEngine{}
	replica := newExternalIndexTestReplica(t, engine)
	writer, err := replica.acquireExternalIndexWriter(ctx, store, key)
	require.NoError(t, err)
	buildExternalIndexTestGeneration(t, ctx, writer, 30)
	require.NoError(t, writer.publish(ctx))
	index := writer.backend.index
	target, err := engine.index(index.scope)
	require.NoError(t, err)
	target.failAfterWrite.Store(true)
	doc := &resource.IndexableDocument{
		Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: "uncertain"},
		RV:  31,
	}
	err = index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{Action: resource.ActionIndex, Doc: doc}}})
	require.Equal(t, codes.DeadlineExceeded, status.Code(err))
	require.NoError(t, writer.release(ctx))
	state, err := readExternalIndexState(ctx, store, key)
	require.NoError(t, err)
	require.NotNil(t, state.Writer)
	require.Equal(t, writer.leaseToken, state.Writer.Token)
}

func TestExternalIndexWriterReusesActiveGeneration(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	key := externalDashboardKey("default")
	ctx = types.WithAuthInfo(ctx, &identity.StaticRequester{
		Type: types.TypeUser, Login: "publisher-test", UserID: 1, UserUID: "u1", Namespace: key.Namespace, IsGrafanaAdmin: true,
	})
	store := &externalIndexPublicationObserver{KV: newTestBadgerKV(t), published: make(chan struct{})}
	storage, storageServer, bus := newExternalIndexTestStorage(t, store)
	create := func(name string) (*resourcepb.ResourceKey, int64) {
		t.Helper()
		docKey := &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: name}
		value := fmt.Appendf(nil, `{"apiVersion":"dashboard.grafana.app/v1","kind":"Dashboard","metadata":{"name":%q,"namespace":%q},"spec":{"title":%q}}`, name, key.Namespace, name)
		resp, err := storageServer.Create(ctx, &resourcepb.CreateRequest{Key: docKey, Value: value})
		require.NoError(t, err)
		return docKey, resp.ResourceVersion
	}
	firstKey, firstRV := create("unchanged")
	selectable, revisions, providers, err := resource.SearchFieldsForManifests(dashboardapp.LocalManifest().ManifestData)
	require.NoError(t, err)
	registry := resource.NewSearchFieldsRegistry(selectable, revisions, providers)
	scanStarted, resumeScan := make(chan struct{}), make(chan struct{})
	writes := make(chan *enginepb.WriteDocumentsRequest, 4)
	engine := &externalIndexTestEngine{afterWrite: func(ctx context.Context, req *enginepb.WriteDocumentsRequest) error {
		select {
		case writes <- req:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}, beforeScan: func(ctx context.Context) error {
		return waitForExternalIndexTestGate(ctx, scanStarted, resumeScan)
	}}
	first := newExternalIndexTestReplica(t, engine)
	first.registry = registry
	writerCtx, stopWriter := context.WithCancel(ctx)
	defer stopWriter()
	stopped := make(chan error, 1)
	go func() {
		stopped <- first.MaintainExternalIndex(writerCtx, storage, key, func(_ context.Context, index resource.ResourceIndex) (int64, error) {
			doc := &resource.IndexableDocument{Key: firstKey, Title: firstKey.Name, RV: firstRV}
			return firstRV, index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{Action: resource.ActionIndex, Doc: doc}}})
		}, nil, nil)
	}()
	select {
	case <-store.published:
	case err := <-stopped:
		t.Fatalf("first writer stopped before publication: %v", err)
	case <-ctx.Done():
		t.Fatal("first writer did not publish", ctx.Err())
	}
	select {
	case subject := <-bus.subscribed:
		require.Equal(t, "us.watch.v1.dashboard.grafana.app.default.dashboards", subject)
	case <-ctx.Done():
		t.Fatal("first writer did not subscribe to dashboard notifications", ctx.Err())
	}
	before, err := readExternalIndexState(ctx, store, key)
	require.NoError(t, err)
	require.Equal(t, before.Active.Generation, before.Writer.Token, "the first writer uses its lease token as the generation, like older writers")
	require.Len(t, writes, 1)
	<-writes

	stopWriter()
	require.ErrorIs(t, <-stopped, context.Canceled)
	released, err := readExternalIndexState(ctx, store, key)
	require.NoError(t, err)
	require.Nil(t, released.Writer, "an idle writer releases its lease on shutdown")
	_, missedRV := create("missed")
	second := newExternalIndexTestReplica(t, engine)
	second.registry = registry
	second.SearchBackend, err = NewBleveBackend(BleveOptions{Root: t.TempDir(), SearchFields: second.registry}, nil)
	require.NoError(t, err)
	var rebuiltUnchanged atomic.Bool
	server, err := resource.NewUninitializedResourceServer(resource.ResourceServerOptions{
		Backend: storage,
		Search: resource.SearchOptions{
			Backend: second, SearchFields: second.registry, InitMinCount: 10,
			Resources: externalIndexTestBuilderSupplier{beforeBuild: func(key *resourcepb.ResourceKey) error {
				if key.Name == firstKey.Name {
					rebuiltUnchanged.Store(true)
				}
				return nil
			}},
		},
		AccessClient: types.FixedAccessClient(true),
	})
	require.NoError(t, err)
	require.NoError(t, server.Init(ctx))
	t.Cleanup(func() { require.NoError(t, server.Stop(context.WithoutCancel(t.Context()))) })
	search := func(name string, wantRV int64) {
		t.Helper()
		resp, err := server.Search(ctx, &resourcepb.ResourceSearchRequest{
			Options: &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}},
			Query:   name, Fields: []string{"title", "rv"}, Limit: 10, ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		})
		require.NoError(t, err)
		require.Equal(t, firstRV, resp.ResourceVersion)
		require.Len(t, resp.Rows, 1)
		require.Equal(t, wantRV, resp.Rows[0].ResourceVersion)
	}
	waitWrite := func(name string) {
		t.Helper()
		select {
		case req := <-writes:
			require.Equal(t, before.Active.Generation, req.IndexScope.Indexes[0].Generation)
			require.Len(t, req.Writes, 1)
			require.Equal(t, name, req.Writes[0].Key.Name)
			require.NotNil(t, req.Writes[0].GetUpsert())
		case <-ctx.Done():
			t.Fatalf("timed out waiting for a write of %s", name)
		}
	}
	search("unchanged", firstRV)
	select {
	case <-scanStarted:
	case <-ctx.Done():
		t.Fatal("the successor did not start a reconciliation scan", ctx.Err())
	}
	_, liveRV := create("live")
	waitWrite("live")
	search("live", liveRV)
	close(resumeScan)
	waitWrite("missed") // The takeover scan repairs the gap without a new notification.
	search("missed", missedRV)

	after, err := readExternalIndexState(ctx, store, key)
	require.NoError(t, err)
	require.Equal(t, before.Active, after.Active)
	require.NotEqual(t, before.Writer.Token, after.Writer.Token)
	require.False(t, rebuiltUnchanged.Load(), "takeover should not rebuild unchanged documents")
	require.Empty(t, writes)
}

func TestExternalIndexWriterRebuildsWhenGenerationCannotBeReused(t *testing.T) {
	t.Run("adapter cannot reconcile", func(t *testing.T) {
		testExternalIndexRebuildAfterHandoff(t, false)
	})
	t.Run("published index is missing", func(t *testing.T) {
		testExternalIndexRebuildAfterHandoff(t, true)
	})
}

func testExternalIndexRebuildAfterHandoff(t *testing.T, indexMissing bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	key := externalDashboardKey("default")
	store := newTestBadgerKV(t)
	engine := &externalIndexTestEngine{}
	if !indexMissing {
		engine.beforeScan = func(context.Context) error {
			return status.Error(codes.Unimplemented, "older adapter")
		}
	}
	first := newExternalIndexTestReplica(t, engine)
	writer, err := first.acquireExternalIndexWriter(ctx, store, key)
	require.NoError(t, err)
	buildExternalIndexTestGeneration(t, ctx, writer, 30)
	require.NoError(t, writer.publish(ctx))
	require.NoError(t, writer.release(ctx))
	if indexMissing {
		engine.generations.Delete(writer.backend.index.scope.Indexes[0].Generation)
	}

	observed := &externalIndexPublicationObserver{KV: store, published: make(chan struct{})}
	storage, storageServer, _ := newExternalIndexTestStorage(t, observed)
	ctx = types.WithAuthInfo(ctx, &identity.StaticRequester{
		Type: types.TypeUser, Login: "publisher-test", UserID: 1, UserUID: "u1", Namespace: key.Namespace, IsGrafanaAdmin: true,
	})
	listKey := &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}
	docKey := proto.CloneOf(listKey)
	docKey.Name = "during-gap"
	created, err := storageServer.Create(ctx, &resourcepb.CreateRequest{
		Key: docKey, Value: []byte(`{"apiVersion":"dashboard.grafana.app/v1","kind":"Dashboard","metadata":{"name":"during-gap","namespace":"default"},"spec":{"title":"During gap"}}`),
	})
	require.NoError(t, err)
	second := newExternalIndexTestReplica(t, engine)
	result := make(chan error, 1)
	go func() {
		result <- second.MaintainExternalIndex(ctx, storage, key, func(ctx context.Context, index resource.ResourceIndex) (int64, error) {
			return storage.ListIterator(ctx, &resourcepb.ListRequest{KeysOnly: true, Options: &resourcepb.ListOptions{Key: listKey}}, func(it resource.ListIterator) error {
				for it.Next() {
					if err := it.Error(); err != nil {
						return err
					}
					docKey := proto.CloneOf(listKey)
					docKey.Name = it.Name()
					doc := &resource.IndexableDocument{Key: docKey, Title: it.Name(), RV: it.ResourceVersion()}
					if err := index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{Action: resource.ActionIndex, Doc: doc}}}); err != nil {
						return err
					}
				}
				return it.Error()
			})
		}, nil, func(scanCtx context.Context, idx resource.ResourceIndex) ([]string, error) {
			for _, err := range idx.ListDocumentRefs(scanCtx, schema.GroupResource{Group: key.Group, Resource: key.Resource}) {
				return nil, err
			}
			return nil, nil
		})
	}()
	select {
	case <-observed.published:
	case err := <-result:
		t.Fatalf("writer stopped before publishing a replacement: %v", err)
	case <-ctx.Done():
		t.Fatal("writer did not publish a replacement", ctx.Err())
	}
	state, err := readExternalIndexState(ctx, store, key)
	require.NoError(t, err)
	require.NotEqual(t, writer.backend.index.scope.Indexes[0].Generation, state.Active.Generation)
	require.GreaterOrEqual(t, state.Active.BuildResourceVersion, created.ResourceVersion)
	index, err := engine.index(&enginepb.IndexScope{Indexes: []*enginepb.IndexReference{{Generation: state.Active.Generation}}})
	require.NoError(t, err)
	index.mu.Lock()
	got := index.docs["during-gap"].GetUpsert().GetResourceVersion()
	index.mu.Unlock()
	require.Equal(t, created.ResourceVersion, got)
	cancel()
	require.ErrorIs(t, <-result, context.Canceled)
}

func TestExternalIndexWriterChecksNotificationLossDuringReplacement(t *testing.T) {
	for _, loseDuringBuild := range []bool{false, true} {
		name := "loss before build"
		if loseDuringBuild {
			name = "loss during build"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			key := externalDashboardKey("default")
			store := newTestBadgerKV(t)
			engine := &externalIndexTestEngine{}
			first, second := newExternalIndexTestReplica(t, engine), newExternalIndexTestReplica(t, engine)
			writer, err := first.acquireExternalIndexWriter(ctx, store, key)
			require.NoError(t, err)
			buildExternalIndexTestGeneration(t, ctx, writer, 30)
			require.NoError(t, writer.publish(ctx))
			require.NoError(t, writer.release(ctx))

			observed := &externalIndexPublicationObserver{KV: store, published: make(chan struct{})}
			next, err := second.acquireExternalIndexWriter(ctx, observed, key)
			require.NoError(t, err)
			require.True(t, next.backend.ready.Load(), "the successor must try to reuse the generation")
			watch := &externalIndexTestLossWatch{}
			result := make(chan error, 1)
			go func() {
				result <- second.runExternalIndexWriter(ctx, watch, key, next, func(context.Context, resource.ResourceIndex) (int64, error) {
					if loseDuringBuild {
						watch.onLost()
					}
					return 45, nil
				}, func(context.Context, resource.ResourceIndex, []string) ([]string, error) {
					// Report loss and reject the old generation on the writer's
					// goroutine so the loss is still queued when fallback starts.
					watch.onLost()
					return nil, status.Error(codes.FailedPrecondition, "old index is missing")
				}, func(context.Context, resource.ResourceIndex) ([]string, error) {
					return nil, nil
				})
			}()
			if loseDuringBuild {
				require.ErrorContains(t, <-result, "may have missed resource updates during the build")
				state, err := readExternalIndexState(ctx, store, key)
				require.NoError(t, err)
				require.Equal(t, writer.backend.index.scope.Indexes[0].Generation, state.Active.Generation)
				return
			}
			select {
			case <-observed.published:
			case err := <-result:
				t.Fatalf("loss reported before the build blocked publication: %v", err)
			case <-ctx.Done():
				t.Fatal("the replacement did not publish", ctx.Err())
			}
			cancel()
			require.ErrorIs(t, <-result, context.Canceled)
		})
	}
}

type externalIndexTestLossWatch struct {
	resource.KVBackend
	onLost func()
}

func (s *externalIndexTestLossWatch) WatchWrittenKeysForResource(_ context.Context, key resource.NamespacedResource, onLost func()) (<-chan *resource.WrittenEvent, error) {
	s.onLost = onLost
	keys := make(chan *resource.WrittenEvent, 1)
	keys <- &resource.WrittenEvent{Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: "dashboard"}}
	return keys, nil
}

func TestExternalIndexWriterReplacesIncompatibleGeneration(t *testing.T) {
	for name, newKV := range map[string]func(*testing.T) kv.KV{"Badger": newTestBadgerKV, "SQLite": newExternalIndexSQLiteKV} {
		t.Run(name, func(t *testing.T) {
			ctx, runner, _, query := newMemoryPostRankSearch(t)
			key := runner.key
			store := &externalIndexTestClock{KV: newKV(t)}
			store.now.Store(1_000)
			engine := &externalIndexTestEngine{}
			first := newExternalIndexTestReplica(t, engine)
			second := newExternalIndexTestReplica(t, engine)
			second.registry = externalIndexTestRegistryAtNewRevision(key)
			query.Options = &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource}}
			query.Query, query.Fields = "Shared", []string{"title", "rv"}

			writer, err := first.acquireExternalIndexWriter(ctx, store, key)
			require.NoError(t, err)
			require.ErrorContains(t, writer.publish(ctx), "has not finished building")
			buildExternalIndexTestGeneration(t, ctx, writer, 30)
			require.NoError(t, writer.publish(ctx))

			store.now.Add(externalIndexWriterTTL.Milliseconds() - 1)
			require.NoError(t, writer.renew(ctx))
			store.now.Add(1)
			_, err = second.acquireExternalIndexWriter(ctx, store, key)
			require.ErrorIs(t, err, errExternalIndexWriterHeld, "renewal keeps the writer past the original expiry")

			require.NoError(t, writer.release(ctx))
			replacement, err := second.acquireExternalIndexWriter(ctx, store, key)
			require.NoError(t, err)
			oldRef, newRef := writer.backend.index.scope.Indexes[0], replacement.backend.index.scope.Indexes[0]
			require.NotEqual(t, oldRef.Generation, newRef.Generation)
			searchBoth := func(wantRV int64) {
				t.Helper()
				for _, replica := range []*routedSearchBackend{first, second} {
					selected, err := replica.RemoteBackendForSearch(ctx, store, key, query)
					require.NoError(t, err)
					require.NotNil(t, selected)
					index := selected.GetIndex(key)
					require.NotNil(t, index)
					resp, err := index.Search(ctx, verbAccessClient{}, query, nil, nil)
					require.NoError(t, err)
					require.Equal(t, wantRV, resp.ResourceVersion)
					require.Len(t, resp.Rows, 1)
					require.Equal(t, fmt.Sprintf("dashboard-%d", wantRV), resp.Rows[0].Key.Name)
				}
			}
			searchBoth(30)
			buildExternalIndexTestGeneration(t, ctx, replacement, 45)
			searchBoth(30)
			require.NoError(t, replacement.publish(ctx))
			searchBoth(45)
			require.ErrorIs(t, writer.publish(ctx), errExternalIndexWriterLost)
		})
	}
}

func TestExternalIndexWriterExpiryIsolatesDelayedFolderWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	key := externalDashboardKey("default")
	store := &externalIndexTestClock{KV: newTestBadgerKV(t)}
	store.now.Store(1_000)
	started, resume := make(chan struct{}), make(chan struct{})
	engine := &externalIndexTestEngine{beforeWrite: func(ctx context.Context, req *enginepb.WriteDocumentsRequest) error {
		if req.Writes[0].GetUpsert().GetResourceVersion() == 31 {
			return waitForExternalIndexTestGate(ctx, started, resume)
		}
		return nil
	}}
	first, second := newExternalIndexTestReplica(t, engine), newExternalIndexTestReplica(t, engine)
	writer, err := first.acquireExternalIndexWriter(ctx, store, key)
	require.NoError(t, err)
	buildExternalIndexTestGeneration(t, ctx, writer, 30)
	require.NoError(t, writer.publish(ctx))
	writeFolder := func(index resource.ResourceIndex, rv int64, folder string) error {
		doc := &resource.IndexableDocument{
			Key:   &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: "dashboard-30"},
			Title: "Shared dashboard", Folder: folder, RV: rv,
		}
		return index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{Action: resource.ActionIndex, Doc: doc}}})
	}
	delayed := make(chan error, 1)
	go func() {
		delayed <- writeFolder(grpcIndexWithWriteContext{grpcSearchIndex: writer.backend.index, ctx: ctx}, 31, "public")
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("old write did not reach the adapter", ctx.Err())
	}
	store.now.Add(externalIndexWriterTTL.Milliseconds())
	next, err := second.acquireExternalIndexWriter(ctx, store, key)
	require.NoError(t, err)
	_, err = next.backend.BuildIndex(ctx, key, -1, "test", func(index resource.ResourceIndex) (int64, error) {
		return 32, writeFolder(index, 32, "restricted")
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
	require.NoError(t, next.publish(ctx))
	close(resume)
	require.NoError(t, <-delayed)
	state, err := readExternalIndexState(ctx, store, key)
	require.NoError(t, err)
	require.NotEqual(t, writer.backend.index.scope.Indexes[0].Generation, state.Active.Generation)
	active, err := engine.index(&enginepb.IndexScope{Indexes: []*enginepb.IndexReference{{Generation: state.Active.Generation}}})
	require.NoError(t, err)
	active.mu.Lock()
	folder := active.docs["dashboard-30"].GetUpsert().GetFolder()
	active.mu.Unlock()
	require.Equal(t, "restricted", folder)
}

func TestExternalIndexWriterDelayedTransition(t *testing.T) {
	for _, tc := range []struct {
		name          string
		publish       bool
		takeoverFirst bool
	}{
		{name: "renew-before-takeover"},
		{name: "publish-before-takeover", publish: true},
		{name: "renew-after-takeover", takeoverFirst: true},
		{name: "publish-after-takeover", publish: true, takeoverFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			key := resource.NamespacedResource{Namespace: "stacks-123", Group: dashboardGroup, Resource: dashboardResource}
			store := &externalIndexTestClock{KV: newTestBadgerKV(t)}
			store.now.Store(1_000)
			engine := &externalIndexTestEngine{}
			first := newExternalIndexTestReplica(t, engine)
			second := newExternalIndexTestReplica(t, engine)
			writer, err := first.acquireExternalIndexWriter(ctx, store, key)
			require.NoError(t, err)
			buildExternalIndexTestGeneration(t, ctx, writer, 30)

			blocked := &externalIndexDelayedBatch{KV: store, started: make(chan struct{}), resume: make(chan struct{})}
			writer.store = blocked
			advance := writer.renew
			if tc.publish {
				advance = writer.publish
			}
			store.now.Add(externalIndexWriterTTL.Milliseconds() / 2)
			result := make(chan error, 1)
			go func() { result <- advance(ctx) }()
			select {
			case <-blocked.started:
			case err := <-result:
				t.Fatalf("transition did not reach Batch: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}

			// The first writer checked its lease before expiry, but its Batch runs after it.
			store.now.Add(externalIndexWriterTTL.Milliseconds()/2 + 1)
			wantWriter, wantActiveRV := writer, int64(30)
			if tc.takeoverFirst {
				wantWriter, err = second.acquireExternalIndexWriter(ctx, store, key)
				require.NoError(t, err)
				if tc.publish {
					wantActiveRV = 45
					buildExternalIndexTestGeneration(t, ctx, wantWriter, wantActiveRV)
					require.NoError(t, wantWriter.publish(ctx))
				}
			}
			close(blocked.resume)
			if tc.takeoverFirst {
				require.ErrorIs(t, <-result, errExternalIndexWriterLost)
			} else {
				require.NoError(t, <-result, "expiry alone does not reserve the next record")
			}
			state, err := readExternalIndexState(ctx, store, key)
			require.NoError(t, err)
			generation := wantWriter.backend.index.scope.Indexes[0].Generation
			require.Equal(t, wantWriter.leaseToken, state.Writer.Token)
			if tc.publish {
				require.NotNil(t, state.Active)
				require.Equal(t, generation, state.Active.Generation)
				require.Equal(t, wantActiveRV, state.Active.BuildResourceVersion)
			} else {
				require.Nil(t, state.Active)
				if !tc.takeoverFirst {
					_, err := second.acquireExternalIndexWriter(ctx, store, key)
					require.ErrorIs(t, err, errExternalIndexWriterHeld, "the late renewal extended the lease")
				}
			}
		})
	}
}

func externalDashboardKey(namespace string) resource.NamespacedResource {
	return resource.NamespacedResource{Namespace: namespace, Group: dashboardGroup, Resource: dashboardResource}
}

func externalIndexTestRegistryAtNewRevision(key resource.NamespacedResource) *resource.SearchFieldsRegistry {
	return resource.NewSearchFieldsRegistry(nil, map[resource.LowerGroupResource]string{
		resource.NewLowerGroupResource(key.Group, key.Resource): "new-test-revision",
	}, nil)
}

func newExternalIndexTestReplica(t *testing.T, engine enginepb.SearchEngineServer) *routedSearchBackend {
	t.Helper()
	return &routedSearchBackend{
		engine:   newQueryTestClient(t, engine),
		registry: resource.NewSearchFieldsRegistry(nil, nil, nil),
		enabled:  func(string) bool { return true },
	}
}

func buildExternalIndexTestGeneration(t *testing.T, ctx context.Context, writer *externalIndexWriter, rv int64) {
	t.Helper()
	backend := writer.backend
	key := backend.index.key
	require.Equal(t, []string{enginepb.FeatureIndexGenerations}, backend.index.scope.RequiredFeatures)
	_, err := backend.BuildIndex(ctx, key, 1, "test", func(index resource.ResourceIndex) (int64, error) {
		doc := &resource.IndexableDocument{
			Key:   &resourcepb.ResourceKey{Namespace: key.Namespace, Group: key.Group, Resource: key.Resource, Name: fmt.Sprintf("dashboard-%d", rv)},
			Title: "Shared dashboard", Folder: "team", RV: rv - 1,
		}
		return rv, index.BulkIndex(&resource.BulkIndexRequest{Items: []*resource.BulkIndexItem{{Action: resource.ActionIndex, Doc: doc}}})
	}, nil, false, time.Time{}, 0, resource.BuildIndexOptions{})
	require.NoError(t, err)
}

type externalIndexTestBuilderSupplier struct {
	beforeBuild func(*resourcepb.ResourceKey) error
}

func (s externalIndexTestBuilderSupplier) GetDocumentBuilders(*resource.SearchFieldsRegistry) ([]resource.DocumentBuilderInfo, error) {
	builder, err := builders.DashboardBuilder(nil)
	if err != nil {
		return nil, err
	}
	namespaced := builder.Namespaced
	builder.Namespaced = func(ctx context.Context, namespace string, blob resource.BlobSupport) (resource.DocumentBuilder, error) {
		b, err := namespaced(ctx, namespace, blob)
		return externalIndexTestBuilder{DocumentBuilder: b, beforeBuild: s.beforeBuild}, err
	}
	return []resource.DocumentBuilderInfo{builder}, nil
}

type externalIndexTestBuilder struct {
	resource.DocumentBuilder
	beforeBuild func(*resourcepb.ResourceKey) error
}

func (b externalIndexTestBuilder) BuildDocument(ctx context.Context, key *resourcepb.ResourceKey, rv int64, value []byte) (*resource.IndexableDocument, error) {
	if err := b.beforeBuild(key); err != nil {
		return nil, err
	}
	return b.DocumentBuilder.BuildDocument(ctx, key, rv, value)
}

type externalIndexPublicationObserver struct {
	kv.KV
	published    chan struct{}
	once         sync.Once
	skipNextBody atomic.Bool
	bodyReads    atomic.Int64
}

type externalIndexWriterReadKey struct{}

func (s *externalIndexPublicationObserver) BatchGet(ctx context.Context, section string, keys []string) iter.Seq2[kv.KeyValue, error] {
	// The resource servers also fetch bodies for watches, independently of indexing.
	if section == kv.DataSection && ctx.Value(externalIndexWriterReadKey{}) != nil {
		s.bodyReads.Add(int64(len(keys)))
		if s.skipNextBody.Swap(false) {
			return func(func(kv.KeyValue, error) bool) {}
		}
	}
	return s.KV.BatchGet(ctx, section, keys)
}

func (s *externalIndexPublicationObserver) Batch(ctx context.Context, section string, ops []kv.BatchOp) error {
	if err := s.KV.Batch(ctx, section, ops); err != nil {
		return err
	}
	if section == kv.ExternalSearchIndexSection {
		for _, op := range ops {
			var state externalIndexState
			if json.Unmarshal(op.Value, &state) == nil && state.Active != nil && state.Writer != nil && state.Writer.Token == state.Active.Generation {
				s.once.Do(func() { close(s.published) })
			}
		}
	}
	return nil
}

type externalIndexTestBus struct {
	conn        *nats.Conn
	subscribed  chan string
	received    chan struct{}
	reconnected chan func()
	dropWrites  atomic.Bool
}

func newExternalIndexTestStorage(t *testing.T, store kv.KV) (resource.KVBackend, resource.ResourceServer, *externalIndexTestBus) {
	t.Helper()
	bus := newExternalIndexTestBus(t)
	storage, err := resource.NewKVStorageBackend(resource.KVBackendOptions{
		KvStore: store, DisableStorageServices: true, EventPublisher: bus, EventSubscriber: bus, EnableNatsNotifier: true,
	})
	require.NoError(t, err)
	server, err := resource.NewResourceServer(resource.ResourceServerOptions{Backend: storage})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, server.Stop(context.WithoutCancel(t.Context()))) })
	return storage, server, bus
}

func newExternalIndexTestBus(t *testing.T) *externalIndexTestBus {
	t.Helper()
	server, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: natsserver.RANDOM_PORT, NoSigs: true, NoLog: true})
	require.NoError(t, err)
	go server.Start()
	t.Cleanup(server.Shutdown)
	require.True(t, server.ReadyForConnections(5*time.Second))
	conn, err := nats.Connect(server.ClientURL())
	require.NoError(t, err)
	t.Cleanup(conn.Close)
	return &externalIndexTestBus{conn: conn, subscribed: make(chan string, 1), received: make(chan struct{}, 1), reconnected: make(chan func(), 1)}
}

func (*externalIndexTestBus) Enabled() bool { return true }

func (b *externalIndexTestBus) Publish(_ context.Context, subject string, data []byte) error {
	if b.dropWrites.Load() {
		return nil
	}
	return b.conn.Publish(subject, data)
}

func (b *externalIndexTestBus) Subscribe(_ context.Context, subject string, handler func(string, []byte), onReconnect func()) (resource.Subscription, error) {
	_, namespace, resourceType, _ := resourcewatch.ParseSubject(subject)
	track := namespace == "default" && resourceType == "dashboards"
	sub, err := b.conn.Subscribe(subject, func(msg *nats.Msg) {
		handler(msg.Subject, msg.Data)
		if track {
			select {
			case b.received <- struct{}{}:
			default:
			}
		}
	})
	if err != nil {
		return nil, err
	}
	if track {
		select {
		case b.subscribed <- subject:
		default:
		}
		select {
		case b.reconnected <- onReconnect:
		default:
		}
	}
	return externalIndexTestSubscription{Subscription: sub, conn: b.conn}, nil
}

type externalIndexTestSubscription struct {
	*nats.Subscription
	conn *nats.Conn
}

func (s externalIndexTestSubscription) WaitReady(ctx context.Context) error {
	return s.conn.FlushWithContext(ctx)
}

type externalIndexTestEngine struct {
	enginepb.UnimplementedSearchEngineServer
	generations  sync.Map // generation → *grpcTestEngine
	afterWrite   func(context.Context, *enginepb.WriteDocumentsRequest) error
	beforeScan   func(context.Context) error
	beforeWrite  func(context.Context, *enginepb.WriteDocumentsRequest) error
	failNextScan atomic.Bool
}

func (e *externalIndexTestEngine) EnsureIndex(ctx context.Context, req *enginepb.EnsureIndexRequest) (*emptypb.Empty, error) {
	scope := req.GetIndexScope()
	if len(scope.GetIndexes()) != 1 || scope.Indexes[0].GetGeneration() == "" {
		return nil, status.Error(codes.InvalidArgument, "expected one generation")
	}
	index, _ := e.generations.LoadOrStore(scope.Indexes[0].Generation, &grpcTestEngine{scope: proto.CloneOf(scope)})
	return index.(*grpcTestEngine).EnsureIndex(ctx, req)
}

func (e *externalIndexTestEngine) index(scope *enginepb.IndexScope) (*grpcTestEngine, error) {
	if len(scope.GetIndexes()) != 1 {
		return nil, status.Error(codes.InvalidArgument, "expected one generation")
	}
	index, ok := e.generations.Load(scope.Indexes[0].GetGeneration())
	if !ok {
		return nil, status.Error(codes.NotFound, "generation not found")
	}
	return index.(*grpcTestEngine), nil
}

func (e *externalIndexTestEngine) WriteDocuments(ctx context.Context, req *enginepb.WriteDocumentsRequest) (*emptypb.Empty, error) {
	if e.beforeWrite != nil {
		if err := e.beforeWrite(ctx, req); err != nil {
			return nil, err
		}
	}
	index, err := e.index(req.GetIndexScope())
	if err != nil {
		return nil, err
	}
	response, err := index.WriteDocuments(ctx, req)
	if err == nil && e.afterWrite != nil {
		err = e.afterWrite(ctx, req)
	}
	return response, err
}

func (e *externalIndexTestEngine) SearchCandidates(ctx context.Context, req *enginepb.SearchCandidatesRequest) (*enginepb.SearchCandidatesResponse, error) {
	index, err := e.index(req.GetIndexScope())
	if err != nil {
		return nil, err
	}
	return index.SearchCandidates(ctx, req)
}

func (e *externalIndexTestEngine) ReadDocuments(ctx context.Context, req *enginepb.ReadDocumentsRequest) (*enginepb.ReadDocumentsResponse, error) {
	index, err := e.index(req.GetIndexScope())
	if err != nil {
		return nil, err
	}
	return index.ReadDocuments(ctx, req)
}

func (e *externalIndexTestEngine) ListDocumentRefs(req *enginepb.ListDocumentRefsRequest, stream enginepb.SearchEngine_ListDocumentRefsServer) error {
	if e.beforeScan != nil {
		if err := e.beforeScan(stream.Context()); err != nil {
			return err
		}
	}
	index, err := e.index(req.GetIndexScope())
	if status.Code(err) == codes.NotFound {
		return status.Error(codes.FailedPrecondition, "create the configured Elasticsearch index first")
	}
	if err != nil {
		return err
	}
	index.mu.Lock()
	refs := make([]*enginepb.DocumentRef, 0, len(index.docs))
	for _, name := range slices.Sorted(maps.Keys(index.docs)) {
		refs = append(refs, &enginepb.DocumentRef{Name: name, ResourceVersion: index.docs[name].GetUpsert().GetResourceVersion()})
	}
	index.mu.Unlock()
	if err := stream.Send(&enginepb.ListDocumentRefsResponse{Refs: refs}); err != nil {
		return err
	}
	if e.failNextScan.Swap(false) {
		return status.Error(codes.Unavailable, "temporary adapter scan error")
	}
	return nil
}

func newExternalIndexSQLiteKV(t *testing.T) kv.KV {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.ExecContext(t.Context(), `CREATE TABLE search_snapshot_manifest (key_path TEXT PRIMARY KEY, value BLOB NOT NULL)`)
	require.NoError(t, err)
	store, err := kv.NewSQLKV(db, "sqlite3")
	require.NoError(t, err)
	return store
}

type externalIndexTestClock struct {
	kv.KV
	now atomic.Int64
}

func (s *externalIndexTestClock) UnixTimestamp(ctx context.Context) (int64, error) {
	return s.now.Load(), ctx.Err()
}

type externalIndexDelayedBatch struct {
	kv.KV
	started chan struct{}
	resume  chan struct{}
}

func (s *externalIndexDelayedBatch) Batch(ctx context.Context, section string, ops []kv.BatchOp) error {
	close(s.started)
	select {
	case <-s.resume:
		return s.KV.Batch(ctx, section, ops)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func saveExternalIndexState(t *testing.T, store kv.KV, key resource.NamespacedResource, slot int, active *publishedExternalIndex) {
	t.Helper()
	value, err := json.Marshal(externalIndexState{Active: active})
	require.NoError(t, err)
	require.NoError(t, store.Batch(t.Context(), kv.ExternalSearchIndexSection, []kv.BatchOp{{
		Mode: kv.BatchOpCreate, Key: fmt.Sprintf("%s%020d", kvResourcePrefix(key), slot), Value: value,
	}}))
}
