package checkscheduler

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-app-sdk/resource"
	advisorv0alpha1 "github.com/grafana/grafana/apps/advisor/pkg/apis/advisor/v0alpha1"
	"github.com/grafana/grafana/apps/advisor/pkg/app/checkregistry"
	"github.com/grafana/grafana/apps/advisor/pkg/app/checks"
	"github.com/grafana/grafana/apps/advisor/pkg/app/metrics"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"golang.org/x/time/rate"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRunner_MT_DiscoveryTwoNamespaces(t *testing.T) {
	var createdNS []string
	var mu sync.Mutex

	old := metav1.NewTime(time.Now().Add(-15 * 24 * time.Hour))
	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			if namespace == "" {
				return &advisorv0alpha1.CheckList{
					Items: []advisorv0alpha1.Check{
						{
							ObjectMeta: metav1.ObjectMeta{
								Namespace:         "stacks-1",
								Name:              "c1",
								CreationTimestamp: old,
								Labels:            map[string]string{checks.TypeLabel: "test-check"},
								Annotations:       map[string]string{checks.StatusAnnotation: checks.StatusAnnotationProcessed},
							},
						},
						{
							ObjectMeta: metav1.ObjectMeta{
								Namespace:         "stacks-2",
								Name:              "c2",
								CreationTimestamp: old,
								Labels:            map[string]string{checks.TypeLabel: "test-check"},
								Annotations:       map[string]string{checks.StatusAnnotation: checks.StatusAnnotationProcessed},
							},
						},
					},
				}, nil
			}
			return &advisorv0alpha1.CheckList{
				Items: []advisorv0alpha1.Check{
					{
						ObjectMeta: metav1.ObjectMeta{
							Namespace:         namespace,
							Name:              "c1",
							CreationTimestamp: old,
							Labels:            map[string]string{checks.TypeLabel: "test-check"},
							Annotations:       map[string]string{checks.StatusAnnotation: checks.StatusAnnotationProcessed},
						},
					},
				},
			}, nil
		},
		createFunc: func(ctx context.Context, id resource.Identifier, obj resource.Object, opts resource.CreateOptions) (resource.Object, error) {
			mu.Lock()
			createdNS = append(createdNS, obj.GetNamespace())
			mu.Unlock()
			return obj, nil
		},
	}
	mockTypes := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			return &advisorv0alpha1.CheckTypeList{
				Items: []advisorv0alpha1.CheckType{
					{
						ObjectMeta: metav1.ObjectMeta{Name: "test-check"},
						Spec:       advisorv0alpha1.CheckTypeSpec{Name: "test-check"},
					},
				},
			}, nil
		},
	}
	reg := &MockCheckService{checks: []checks.Check{&mockCheck{id: "test-check"}}}
	runner := createTestMTRunner(mockClient, mockTypes, reg)

	err := runAndTimeout(runner)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	mu.Lock()
	defer mu.Unlock()
	assert.Contains(t, createdNS, "stacks-1")
	assert.Contains(t, createdNS, "stacks-2")
}

func TestDiscoverNamespaces_Pagination(t *testing.T) {
	var listCalls atomic.Int32
	old := metav1.NewTime(time.Now().Add(-15 * 24 * time.Hour))

	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			assert.Equal(t, resource.NamespaceAll, namespace)
			n := listCalls.Add(1)
			if n == 1 {
				assert.Equal(t, "", options.Continue, "first cluster list should have empty continue")
				return &advisorv0alpha1.CheckList{
					ListMeta: metav1.ListMeta{Continue: "page-2"},
					Items: []advisorv0alpha1.Check{
						{
							ObjectMeta: metav1.ObjectMeta{
								Namespace:         "stacks-1",
								Name:              "a",
								CreationTimestamp: old,
								Labels:            map[string]string{checks.TypeLabel: "x"},
							},
						},
					},
				}, nil
			}
			assert.Equal(t, "page-2", options.Continue, "second cluster list must pass continue token")
			return &advisorv0alpha1.CheckList{
				Items: []advisorv0alpha1.Check{
					{
						ObjectMeta: metav1.ObjectMeta{
							Namespace:         "stacks-2",
							Name:              "b",
							CreationTimestamp: old,
							Labels:            map[string]string{checks.TypeLabel: "x"},
						},
					},
				},
			}, nil
		},
	}
	r := &Runner{
		checksMetadata: metadataGetterFromClient(mockClient),
		log:            &logging.NoOpLogger{},
	}
	ns, states, err := r.discoverNamespaces(t.Context(), &logging.NoOpLogger{})
	assert.NoError(t, err)
	assert.Equal(t, []string{"stacks-1", "stacks-2"}, ns)
	assert.Len(t, states, 2)
	assert.Equal(t, int32(2), listCalls.Load())
}

func TestDiscoverNamespaces_LatestCreationAcrossPages(t *testing.T) {
	older := metav1.NewTime(time.Now().Add(-15 * 24 * time.Hour))
	newer := metav1.NewTime(time.Now().Add(-8 * 24 * time.Hour))
	check := func(ns, name string, created metav1.Time) advisorv0alpha1.Check {
		return advisorv0alpha1.Check{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, CreationTimestamp: created}}
	}
	// stacks-1 spans both pages, with its newest Check on the first page and an
	// older one on the second: folding page by page must keep the newest.
	pages := []*advisorv0alpha1.CheckList{
		{
			ListMeta: metav1.ListMeta{Continue: "page-2"},
			Items:    []advisorv0alpha1.Check{check("stacks-1", "a", newer)},
		},
		{
			ListMeta: metav1.ListMeta{Continue: "page-3"},
			Items:    []advisorv0alpha1.Check{check("stacks-1", "b", older), check("stacks-2", "c", older)},
		},
		{
			Items: []advisorv0alpha1.Check{check("stacks-2", "d", newer)},
		},
	}
	var listCalls atomic.Int32
	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			n := listCalls.Add(1)
			return pages[n-1], nil
		},
	}
	r := &Runner{
		checksMetadata: metadataGetterFromClient(mockClient),
		log:            &logging.NoOpLogger{},
	}
	ns, states, err := r.discoverNamespaces(t.Context(), &logging.NoOpLogger{})
	assert.NoError(t, err)
	assert.Equal(t, []string{"stacks-1", "stacks-2"}, ns)
	assert.Equal(t, newer.Time, states["stacks-1"].lastCreated)
	assert.Equal(t, newer.Time, states["stacks-2"].lastCreated)
	assert.Equal(t, int32(3), listCalls.Load())
}

func TestDiscoverNamespaces_PageErrorFailsDiscovery(t *testing.T) {
	old := metav1.NewTime(time.Now().Add(-15 * 24 * time.Hour))
	var listCalls atomic.Int32
	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			if listCalls.Add(1) == 1 {
				return &advisorv0alpha1.CheckList{
					ListMeta: metav1.ListMeta{Continue: "page-2"},
					Items: []advisorv0alpha1.Check{
						{ObjectMeta: metav1.ObjectMeta{Namespace: "stacks-1", Name: "a", CreationTimestamp: old}},
					},
				}, nil
			}
			return nil, errors.New("page 2 failed")
		},
	}
	r := &Runner{
		checksMetadata: metadataGetterFromClient(mockClient),
		log:            &logging.NoOpLogger{},
	}
	ns, states, err := r.discoverNamespaces(t.Context(), &logging.NoOpLogger{})
	assert.Error(t, err)
	assert.Nil(t, ns)
	assert.Nil(t, states)
}

func TestDiscoverNamespaces_IgnoresNonStacksNamespaces(t *testing.T) {
	old := metav1.NewTime(time.Now().Add(-15 * 24 * time.Hour))
	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			return &advisorv0alpha1.CheckList{
				Items: []advisorv0alpha1.Check{
					{
						ObjectMeta: metav1.ObjectMeta{
							Namespace:         "stacks-42",
							Name:              "a",
							CreationTimestamp: old,
						},
					},
					{
						ObjectMeta: metav1.ObjectMeta{
							Namespace:         "default",
							Name:              "b",
							CreationTimestamp: old,
						},
					},
					{
						ObjectMeta: metav1.ObjectMeta{
							Namespace:         "grafana",
							Name:              "c",
							CreationTimestamp: old,
						},
					},
					{
						ObjectMeta: metav1.ObjectMeta{
							Namespace:         "stacks-not-a-number",
							Name:              "d",
							CreationTimestamp: old,
						},
					},
					{
						ObjectMeta: metav1.ObjectMeta{
							Namespace:         "org-2",
							Name:              "e",
							CreationTimestamp: old,
						},
					},
				},
			}, nil
		},
	}
	r := &Runner{
		checksMetadata: metadataGetterFromClient(mockClient),
		log:            &logging.NoOpLogger{},
	}
	ns, states, err := r.discoverNamespaces(t.Context(), &logging.NoOpLogger{})
	assert.NoError(t, err)
	assert.Equal(t, []string{"stacks-42"}, ns)
	assert.Len(t, states, 1)
	assert.Equal(t, old.Time, states["stacks-42"].lastCreated)
}

func TestDiscoverNamespaces_SkipsPendingDeleteNamespaces(t *testing.T) {
	old := metav1.NewTime(time.Now().Add(-15 * 24 * time.Hour))
	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			return &advisorv0alpha1.CheckList{
				Items: []advisorv0alpha1.Check{
					{ObjectMeta: metav1.ObjectMeta{Namespace: "stacks-1", Name: "live", CreationTimestamp: old}},
					// One labelled Check is enough to drop the whole namespace, wherever it sits in the list.
					{ObjectMeta: metav1.ObjectMeta{Namespace: "stacks-2", Name: "a", CreationTimestamp: old}},
					{ObjectMeta: metav1.ObjectMeta{
						Namespace: "stacks-2", Name: "b", CreationTimestamp: old,
						Labels: map[string]string{pendingDeleteLabel: "true"},
					}},
					// Only the exact value "true" marks a namespace as pending delete.
					{ObjectMeta: metav1.ObjectMeta{
						Namespace: "stacks-3", Name: "c", CreationTimestamp: old,
						Labels: map[string]string{pendingDeleteLabel: "false"},
					}},
				},
			}, nil
		},
	}
	r := &Runner{
		checksMetadata: metadataGetterFromClient(mockClient),
		log:            &logging.NoOpLogger{},
	}
	ns, states, err := r.discoverNamespaces(t.Context(), &logging.NoOpLogger{})
	assert.NoError(t, err)
	assert.Equal(t, []string{"stacks-1", "stacks-3"}, ns)
	assert.Len(t, states, 2)
	assert.NotContains(t, states, "stacks-2")
}

func TestRunner_MT_ErrorIsolation(t *testing.T) {
	old := metav1.NewTime(time.Now().Add(-15 * 24 * time.Hour))
	var mu sync.Mutex
	var created []string

	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			if namespace == "" {
				return &advisorv0alpha1.CheckList{
					Items: []advisorv0alpha1.Check{
						{
							ObjectMeta: metav1.ObjectMeta{
								Namespace: "stacks-1", Name: "a", CreationTimestamp: old,
								Labels:      map[string]string{checks.TypeLabel: "test-check"},
								Annotations: map[string]string{checks.StatusAnnotation: checks.StatusAnnotationProcessed},
							},
						},
						{
							ObjectMeta: metav1.ObjectMeta{
								Namespace: "stacks-2", Name: "b", CreationTimestamp: old,
								Labels:      map[string]string{checks.TypeLabel: "test-check"},
								Annotations: map[string]string{checks.StatusAnnotation: checks.StatusAnnotationProcessed},
							},
						},
					},
				}, nil
			}
			return &advisorv0alpha1.CheckList{
				Items: []advisorv0alpha1.Check{
					{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: namespace, Name: "c", CreationTimestamp: old,
							Labels:      map[string]string{checks.TypeLabel: "test-check"},
							Annotations: map[string]string{checks.StatusAnnotation: checks.StatusAnnotationProcessed},
						},
					},
				},
			}, nil
		},
		createFunc: func(ctx context.Context, id resource.Identifier, obj resource.Object, opts resource.CreateOptions) (resource.Object, error) {
			ns := obj.GetNamespace()
			if ns == "stacks-2" {
				return nil, errors.New("simulated create failure")
			}
			mu.Lock()
			created = append(created, ns)
			mu.Unlock()
			return obj, nil
		},
	}
	mockTypes := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			return &advisorv0alpha1.CheckTypeList{
				Items: []advisorv0alpha1.CheckType{
					{ObjectMeta: metav1.ObjectMeta{Name: "test-check"}, Spec: advisorv0alpha1.CheckTypeSpec{Name: "test-check"}},
				},
			}, nil
		},
	}
	reg := &MockCheckService{checks: []checks.Check{&mockCheck{id: "test-check"}}}
	runner := createTestMTRunner(mockClient, mockTypes, reg)
	err := runAndTimeout(runner)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	mu.Lock()
	defer mu.Unlock()
	assert.Contains(t, created, "stacks-1")
	assert.NotContains(t, created, "stacks-2")
}

// TestRunTickParallelMT_TicksAllStaleNamespaces exercises the parallel tick
// fan-out with many namespaces and a low concurrency cap so that worker
// goroutines run simultaneously (with -race, this also guards against
// concurrent access to the shared maps). Every namespace starts stale, so we
// assert that createChecks ran for each one — the observable effect of a tick,
// rather than a mutation of the caller's read-only timestamps map.
func TestRunTickParallelMT_TicksAllStaleNamespaces(t *testing.T) {
	const namespaceCount = 200
	stale := time.Now().Add(-30 * 24 * time.Hour)

	var mu sync.Mutex
	created := make(map[string]bool, namespaceCount)
	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			return checkListWithOne(namespace), nil
		},
		createFunc: func(ctx context.Context, id resource.Identifier, obj resource.Object, opts resource.CreateOptions) (resource.Object, error) {
			mu.Lock()
			created[obj.GetNamespace()] = true
			mu.Unlock()
			return obj, nil
		},
		deleteFunc: func(ctx context.Context, id resource.Identifier, opts resource.DeleteOptions) error {
			return nil
		},
	}
	mockTypes := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			return &advisorv0alpha1.CheckTypeList{Items: []advisorv0alpha1.CheckType{}}, nil
		},
	}
	reg := &MockCheckService{checks: []checks.Check{&mockCheck{id: "test-check"}}}
	runner := createTestMTRunnerWithConcurrency(mockClient, mockTypes, reg)

	namespaces := make([]string, 0, namespaceCount)
	states := make(map[string]*namespaceState, namespaceCount)
	for i := range namespaceCount {
		ns := fmt.Sprintf("stacks-%d", i)
		namespaces = append(namespaces, ns)
		states[ns] = stateWithChecks(map[string]time.Time{"test-check": stale})
	}

	runner.runTickParallelMT(t.Context(), &logging.NoOpLogger{}, namespaces, states)

	mu.Lock()
	defer mu.Unlock()
	for _, ns := range namespaces {
		assert.True(t, created[ns], "expected createChecks to run for %s", ns)
	}
}

// TestRunner_MT_InitialDiscoveryFailure verifies that a failure on the
// boot-time cluster-wide Check list tears down the runner with the underlying
// error wrapped, so the app-sdk runtime can surface it rather than letting the
// scheduler silently keep running with no namespaces.
func TestRunner_MT_InitialDiscoveryFailure(t *testing.T) {
	bootErr := errors.New("boom")
	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			return nil, bootErr
		},
	}
	mockTypes := &MockClient{}
	runner := createTestMTRunner(mockClient, mockTypes, &MockCheckService{checks: []checks.Check{}})

	err := runAndTimeout(runner)
	assert.ErrorIs(t, err, bootErr)
	assert.NotErrorIs(t, err, context.DeadlineExceeded)
}

// TestTickNamespace_SyncsCheckTypesBeforeCreatingChecks verifies that a stale
// namespace gets its CheckTypes synced with the in-process registry before any
// Check is created. In MT, CheckType registration is otherwise on-demand (the
// "register" endpoint), so without this ordering a tick could create Checks
// for types whose CheckType resource doesn't exist yet in the namespace.
func TestTickNamespace_SyncsCheckTypesBeforeCreatingChecks(t *testing.T) {
	var order []string
	var mu sync.Mutex
	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			return checkListWithOne(namespace), nil
		},
		createFunc: func(ctx context.Context, id resource.Identifier, obj resource.Object, opts resource.CreateOptions) (resource.Object, error) {
			mu.Lock()
			order = append(order, "create")
			mu.Unlock()
			return obj, nil
		},
	}
	r := &Runner{
		checkRegistry:  &MockCheckService{checks: []checks.Check{&mockCheck{id: "test-check"}}},
		checksClient:   mockClient,
		checksMetadata: metadataGetterFromClient(mockClient),
		checkTypeSyncer: &mockCheckTypeSyncer{
			syncFunc: func(ctx context.Context, logger logging.Logger, namespace string) error {
				mu.Lock()
				order = append(order, "sync:"+namespace)
				mu.Unlock()
				return nil
			},
		},
		defaultEvalInterval: 1 * time.Hour,
		maxHistory:          defaultMaxHistory,
		log:                 &logging.NoOpLogger{},
	}
	_, err := r.tickNamespace(t.Context(), &logging.NoOpLogger{}, "stacks-1")
	assert.NoError(t, err)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"sync:stacks-1", "create"}, order)
}

// TestTickNamespace_SyncFailureAbortsCheckCreation verifies that a CheckType
// sync failure aborts the tick before any Check is created, so the namespace
// stays stale and is retried on the next tick.
func TestTickNamespace_SyncFailureAbortsCheckCreation(t *testing.T) {
	var createCalled atomic.Bool
	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			return checkListWithOne(namespace), nil
		},
		createFunc: func(ctx context.Context, id resource.Identifier, obj resource.Object, opts resource.CreateOptions) (resource.Object, error) {
			createCalled.Store(true)
			return obj, nil
		},
	}
	syncErr := errors.New("sync failed")
	r := &Runner{
		checkRegistry:  &MockCheckService{checks: []checks.Check{&mockCheck{id: "test-check"}}},
		checksClient:   mockClient,
		checksMetadata: metadataGetterFromClient(mockClient),
		checkTypeSyncer: &mockCheckTypeSyncer{
			syncFunc: func(ctx context.Context, logger logging.Logger, namespace string) error {
				return syncErr
			},
		},
		defaultEvalInterval: 1 * time.Hour,
		maxHistory:          defaultMaxHistory,
		log:                 &logging.NoOpLogger{},
	}
	ran, err := r.tickNamespace(t.Context(), &logging.NoOpLogger{}, "stacks-1")
	assert.ErrorIs(t, err, syncErr)
	assert.False(t, ran)
	assert.False(t, createCalled.Load(), "tickNamespace must not create checks when CheckType sync fails")
}

// TestTickNamespace_NamespaceSkipper verifies that a stale namespace is skipped, and counted
// with the reason, when the check registry returns a skip reason for it, and is ticked as
// usual when it returns none or the lookup fails.
func TestTickNamespace_NamespaceSkipper(t *testing.T) {
	tests := []struct {
		name       string
		reason     string
		err        error
		wantCreate bool
		wantResult string
	}{
		{name: "stack deleted", reason: "stack_deleted", wantCreate: false, wantResult: "skipped_stack_deleted"},
		{name: "no plugins registered", reason: "no_plugins", wantCreate: false, wantResult: "skipped_no_plugins"},
		{name: "no reason", wantCreate: true, wantResult: "success"},
		{name: "lookup fails", err: errors.New("cloud config unavailable"), wantCreate: true, wantResult: "success"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var createCalled atomic.Bool
			var lookedUp string
			mockClient := &MockClient{
				listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
					return checkListWithOne(namespace), nil
				},
				createFunc: func(ctx context.Context, id resource.Identifier, obj resource.Object, opts resource.CreateOptions) (resource.Object, error) {
					createCalled.Store(true)
					return obj, nil
				},
			}
			r := &Runner{
				checkRegistry: &mockNamespaceSkipperCheckService{
					MockCheckService: MockCheckService{checks: []checks.Check{&mockCheck{id: "test-check"}}},
					skipReasonFunc: func(ctx context.Context, namespace string) (string, error) {
						lookedUp = namespace
						return tt.reason, tt.err
					},
				},
				checksClient:        mockClient,
				checksMetadata:      metadataGetterFromClient(mockClient),
				checkTypeSyncer:     &mockCheckTypeSyncer{},
				defaultEvalInterval: 1 * time.Hour,
				maxHistory:          defaultMaxHistory,
				log:                 &logging.NoOpLogger{},
			}
			before := testutil.ToFloat64(metrics.MTSchedulerNamespaceTicksTotal.WithLabelValues(tt.wantResult))
			ran, err := r.tickNamespace(t.Context(), &logging.NoOpLogger{}, "stacks-1")
			assert.NoError(t, err)
			assert.Equal(t, "stacks-1", lookedUp)
			assert.Equal(t, tt.wantCreate, createCalled.Load())
			assert.Equal(t, before+1, testutil.ToFloat64(metrics.MTSchedulerNamespaceTicksTotal.WithLabelValues(tt.wantResult)))
			assert.Equal(t, tt.wantCreate, ran)
		})
	}
}

// TestDiscoverNamespaces_CollectsCheckState verifies that discovery records,
// per namespace, the Check count and newest creation time of each check type
// and whether any Check is unprocessed.
func TestDiscoverNamespaces_CollectsCheckState(t *testing.T) {
	older := metav1.NewTime(time.Now().Add(-15 * 24 * time.Hour))
	newer := metav1.NewTime(time.Now().Add(-8 * 24 * time.Hour))
	check := func(ns, name, checkType, status string, created metav1.Time) advisorv0alpha1.Check {
		c := advisorv0alpha1.Check{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, CreationTimestamp: created}}
		if checkType != "" {
			c.Labels = map[string]string{checks.TypeLabel: checkType}
		}
		if status != "" {
			c.Annotations = map[string]string{checks.StatusAnnotation: status}
		}
		return c
	}
	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			return &advisorv0alpha1.CheckList{Items: []advisorv0alpha1.Check{
				check("stacks-1", "a1", "a", checks.StatusAnnotationProcessed, older),
				check("stacks-1", "a2", "a", checks.StatusAnnotationProcessed, newer),
				check("stacks-1", "a3", "a", "", older),
				check("stacks-1", "b1", "b", checks.StatusAnnotationError, older),
				check("stacks-1", "untyped", "", checks.StatusAnnotationProcessed, newer),
				check("stacks-2", "a1", "a", checks.StatusAnnotationProcessed, older),
			}}, nil
		},
	}
	r := &Runner{
		checksMetadata: metadataGetterFromClient(mockClient),
		log:            &logging.NoOpLogger{},
	}
	ns, states, err := r.discoverNamespaces(t.Context(), &logging.NoOpLogger{})
	assert.NoError(t, err)
	assert.Equal(t, []string{"stacks-1", "stacks-2"}, ns)

	s1 := states["stacks-1"]
	assert.Equal(t, map[string]int{"a": 3, "b": 1}, s1.countByType)
	assert.Equal(t, map[string]time.Time{"a": newer.Time, "b": older.Time}, s1.lastCreatedByType)
	assert.Equal(t, newer.Time, s1.lastCreated)
	assert.True(t, s1.hasUnprocessed)

	s2 := states["stacks-2"]
	assert.Equal(t, map[string]int{"a": 1}, s2.countByType)
	assert.False(t, s2.hasUnprocessed)
}

// TestRunInitialCleanupParallelMT_OnlyListsNamespacesWithWork verifies that
// the initial cleanup lists Checks only in namespaces whose discovered state
// has a check type over maxHistory or an unprocessed Check, and only for the
// step that needs it.
func TestRunInitialCleanupParallelMT_OnlyListsNamespacesWithWork(t *testing.T) {
	var mu sync.Mutex
	listed := map[string]int{}
	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			mu.Lock()
			listed[namespace]++
			mu.Unlock()
			return &advisorv0alpha1.CheckList{Items: []advisorv0alpha1.Check{}}, nil
		},
	}
	runner := createTestMTRunner(mockClient, &MockClient{}, &MockCheckService{})
	runner.maxHistory = 2

	now := time.Now()
	clean := stateWithChecks(map[string]time.Time{"a": now})
	clean.countByType["a"] = 2
	overHistory := stateWithChecks(map[string]time.Time{"a": now})
	overHistory.countByType["a"] = 3
	unprocessed := stateWithChecks(map[string]time.Time{"a": now})
	unprocessed.hasUnprocessed = true
	both := stateWithChecks(map[string]time.Time{"a": now})
	both.countByType["a"] = 3
	both.hasUnprocessed = true
	states := map[string]*namespaceState{
		"stacks-1": clean,
		"stacks-2": overHistory,
		"stacks-3": unprocessed,
		"stacks-4": both,
	}

	runner.runInitialCleanupParallelMT(t.Context(), &logging.NoOpLogger{}, []string{"stacks-1", "stacks-2", "stacks-3", "stacks-4"}, states)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, map[string]int{"stacks-2": 1, "stacks-3": 1, "stacks-4": 2}, listed)
}

// TestRunTickParallelMT_DueByCheckType verifies that a namespace is due when
// any registered check type it has Checks for has only Checks older than the
// evaluation interval. A registered type with no Check doesn't make the
// namespace due, and a namespace with no Checks at all is never ticked.
func TestRunTickParallelMT_DueByCheckType(t *testing.T) {
	recent := time.Now().Add(-1 * time.Minute)
	stale := time.Now().Add(-2 * time.Hour)

	var mu sync.Mutex
	created := map[string]bool{}
	mockClient := &MockClient{
		createFunc: func(ctx context.Context, id resource.Identifier, obj resource.Object, opts resource.CreateOptions) (resource.Object, error) {
			mu.Lock()
			created[obj.GetNamespace()] = true
			mu.Unlock()
			return obj, nil
		},
	}
	reg := &MockCheckService{checks: []checks.Check{&mockCheck{id: "a"}, &mockCheck{id: "b"}}}
	runner := createTestMTRunner(mockClient, &MockClient{}, reg)
	runner.defaultEvalInterval = time.Hour

	states := map[string]*namespaceState{
		"stacks-1": stateWithChecks(map[string]time.Time{"a": recent, "b": recent}),
		"stacks-2": stateWithChecks(map[string]time.Time{"a": recent, "b": stale}),
		"stacks-3": stateWithChecks(map[string]time.Time{"a": recent}),
		"stacks-4": stateWithChecks(map[string]time.Time{"a": recent, "b": recent, "unregistered": stale}),
		"stacks-5": stateWithChecks(map[string]time.Time{"a": stale}),
		"stacks-6": stateWithChecks(map[string]time.Time{"unregistered": stale}),
		"stacks-7": stateWithChecks(map[string]time.Time{"unregistered": recent}),
	}
	// stacks-8 has no state: it has no Checks, so Advisor is off there.
	namespaces := []string{"stacks-1", "stacks-2", "stacks-3", "stacks-4", "stacks-5", "stacks-6", "stacks-7", "stacks-8"}

	runner.runTickParallelMT(t.Context(), &logging.NoOpLogger{}, namespaces, states)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, map[string]bool{"stacks-2": true, "stacks-5": true, "stacks-6": true}, created)
}

// TestRunTickParallelMT_RateLimitsDueNamespaces verifies that due namespaces
// are started at the configured rate and that namespaces skipped without API
// calls don't consume the rate.
func TestRunTickParallelMT_RateLimitsDueNamespaces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recent := time.Now().Add(-1 * time.Minute)
		stale := time.Now().Add(-2 * time.Hour)

		var created atomic.Int32
		mockClient := &MockClient{
			createFunc: func(ctx context.Context, id resource.Identifier, obj resource.Object, opts resource.CreateOptions) (resource.Object, error) {
				created.Add(1)
				return obj, nil
			},
		}
		reg := &MockCheckService{checks: []checks.Check{&mockCheck{id: "test-check"}}}
		runner := createTestMTRunner(mockClient, &MockClient{}, reg)
		runner.defaultEvalInterval = time.Hour
		runner.mtNamespaceRate = 1

		states := map[string]*namespaceState{}
		namespaces := make([]string, 0, 5)
		for i := range 5 {
			ns := fmt.Sprintf("stacks-%d", i+1)
			namespaces = append(namespaces, ns)
			last := stale
			if i%2 == 1 {
				last = recent
			}
			states[ns] = stateWithChecks(map[string]time.Time{"test-check": last})
		}

		start := time.Now()
		runner.runTickParallelMT(t.Context(), &logging.NoOpLogger{}, namespaces, states)
		elapsed := time.Since(start)

		assert.Equal(t, int32(3), created.Load())
		// Three due namespaces at 1/s with a burst of 1: the first starts at
		// once and the other two wait one second each.
		assert.GreaterOrEqual(t, elapsed, 2*time.Second)
		assert.Less(t, elapsed, 3*time.Second)
	})
}

// TestRunTickParallelMT_NamespaceBecomesDueDuringTick verifies that the
// evaluation deadline is computed when each namespace is reached, so a
// namespace that becomes stale while earlier namespaces wait for the rate
// limiter is ticked in the same pass.
func TestRunTickParallelMT_NamespaceBecomesDueDuringTick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const evalInterval = time.Hour
		stale := time.Now().Add(-2 * evalInterval)
		// Due half a second after the tick starts. It is reached after the
		// second namespace waited one second for the limiter.
		dueSoon := time.Now().Add(-evalInterval + 500*time.Millisecond)

		var mu sync.Mutex
		created := map[string]bool{}
		mockClient := &MockClient{
			createFunc: func(ctx context.Context, id resource.Identifier, obj resource.Object, opts resource.CreateOptions) (resource.Object, error) {
				mu.Lock()
				created[obj.GetNamespace()] = true
				mu.Unlock()
				return obj, nil
			},
		}
		reg := &MockCheckService{checks: []checks.Check{&mockCheck{id: "test-check"}}}
		runner := createTestMTRunner(mockClient, &MockClient{}, reg)
		runner.defaultEvalInterval = evalInterval
		runner.mtNamespaceRate = 1

		states := map[string]*namespaceState{
			"stacks-1": stateWithChecks(map[string]time.Time{"test-check": stale}),
			"stacks-2": stateWithChecks(map[string]time.Time{"test-check": stale}),
			"stacks-3": stateWithChecks(map[string]time.Time{"test-check": dueSoon}),
		}

		runner.runTickParallelMT(t.Context(), &logging.NoOpLogger{}, []string{"stacks-1", "stacks-2", "stacks-3"}, states)

		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, map[string]bool{"stacks-1": true, "stacks-2": true, "stacks-3": true}, created)
	})
}

// TestTickNamespace_SkipsWhenChecksWereDeleted verifies that a namespace that
// was due at discovery but has no Checks left when its tick runs is skipped:
// no CheckType sync and no Check creation.
func TestTickNamespace_SkipsWhenChecksWereDeleted(t *testing.T) {
	var createCalled, syncCalled atomic.Bool
	mockClient := &MockClient{
		listFunc: func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			assert.Equal(t, "stacks-1", namespace)
			assert.Equal(t, 1, options.Limit)
			return &advisorv0alpha1.CheckList{Items: []advisorv0alpha1.Check{}}, nil
		},
		createFunc: func(ctx context.Context, id resource.Identifier, obj resource.Object, opts resource.CreateOptions) (resource.Object, error) {
			createCalled.Store(true)
			return obj, nil
		},
	}
	r := &Runner{
		checkRegistry:  &MockCheckService{checks: []checks.Check{&mockCheck{id: "test-check"}}},
		checksClient:   mockClient,
		checksMetadata: metadataGetterFromClient(mockClient),
		checkTypeSyncer: &mockCheckTypeSyncer{
			syncFunc: func(ctx context.Context, logger logging.Logger, namespace string) error {
				syncCalled.Store(true)
				return nil
			},
		},
		defaultEvalInterval: 1 * time.Hour,
		maxHistory:          defaultMaxHistory,
		log:                 &logging.NoOpLogger{},
	}
	before := testutil.ToFloat64(metrics.MTSchedulerNamespaceTicksTotal.WithLabelValues("skipped_no_checks"))

	ran, err := r.tickNamespace(t.Context(), &logging.NoOpLogger{}, "stacks-1")

	assert.NoError(t, err)
	assert.False(t, ran)
	assert.False(t, syncCalled.Load(), "tickNamespace must not sync CheckTypes in a namespace without Checks")
	assert.False(t, createCalled.Load(), "tickNamespace must not create Checks in a namespace without Checks")
	assert.Equal(t, before+1, testutil.ToFloat64(metrics.MTSchedulerNamespaceTicksTotal.WithLabelValues("skipped_no_checks")))
}

// TestPacedGroup_SpacesStartsWhenSlotsAreBusy verifies that consecutive
// starts stay at least one rate interval apart when every slot is busy for
// longer than that interval and several slots free up at once.
func TestPacedGroup_SpacesStartsWhenSlotsAreBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const concurrency = 2
		release := time.Now().Add(10 * time.Second)
		group := newPacedGroup(1, concurrency)

		var mu sync.Mutex
		var starts []time.Time
		for range 4 {
			err := group.Go(t.Context(), func() {
				mu.Lock()
				starts = append(starts, time.Now())
				mu.Unlock()
				time.Sleep(time.Until(release))
			})
			assert.NoError(t, err)
		}
		group.Wait()

		mu.Lock()
		defer mu.Unlock()
		assert.Len(t, starts, 4)
		sort.Slice(starts, func(i, j int) bool { return starts[i].Before(starts[j]) })
		for i := 1; i < len(starts); i++ {
			assert.GreaterOrEqual(t, starts[i].Sub(starts[i-1]), time.Second, "start %d came too soon after start %d", i, i-1)
		}
	})
}

// TestPacedGroup_StopsWhenContextIsDone verifies that Go returns the context
// error without running the function once the context is done.
func TestPacedGroup_StopsWhenContextIsDone(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	group := newPacedGroup(rate.Inf, 1)
	var ran atomic.Bool

	err := group.Go(ctx, func() { ran.Store(true) })
	group.Wait()

	assert.ErrorIs(t, err, context.Canceled)
	assert.False(t, ran.Load())
}

// MT test helpers

// checkListWithOne returns a list with one processed Check in the namespace.
func checkListWithOne(namespace string) *advisorv0alpha1.CheckList {
	return &advisorv0alpha1.CheckList{Items: []advisorv0alpha1.Check{{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:         namespace,
			Name:              "existing",
			CreationTimestamp: metav1.NewTime(time.Now().Add(-30 * 24 * time.Hour)),
			Labels:            map[string]string{checks.TypeLabel: "test-check"},
			Annotations:       map[string]string{checks.StatusAnnotation: checks.StatusAnnotationProcessed},
		},
	}}}
}

// stateWithChecks returns a namespaceState with one Check per type, created
// at the given time.
func stateWithChecks(lastByType map[string]time.Time) *namespaceState {
	s := newNamespaceState()
	for checkType, created := range lastByType {
		s.lastCreatedByType[checkType] = created
		s.countByType[checkType] = 1
		if created.After(s.lastCreated) {
			s.lastCreated = created
		}
	}
	return s
}

type mockNamespaceSkipperCheckService struct {
	MockCheckService
	skipReasonFunc func(ctx context.Context, namespace string) (string, error)
}

func (m *mockNamespaceSkipperCheckService) SkipReason(ctx context.Context, namespace string) (string, error) {
	return m.skipReasonFunc(ctx, namespace)
}

// createTestMTRunner returns a Runner with no stackID and no orgService,
// which routes Run() to the multi-tenant scheduler path.
func createTestMTRunner(checkClient, typesClient *MockClient, checkRegistry checkregistry.CheckService) *Runner {
	return createTestMTRunnerWithConcurrency(checkClient, typesClient, checkRegistry)
}

func createTestMTRunnerWithConcurrency(checkClient, typesClient *MockClient, checkRegistry checkregistry.CheckService) *Runner {
	if checkClient.listFunc == nil {
		checkClient.listFunc = func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			if namespace == resource.NamespaceAll {
				return &advisorv0alpha1.CheckList{Items: []advisorv0alpha1.Check{}}, nil
			}
			return checkListWithOne(namespace), nil
		}
	}
	if checkClient.createFunc == nil {
		checkClient.createFunc = func(ctx context.Context, id resource.Identifier, obj resource.Object, opts resource.CreateOptions) (resource.Object, error) {
			return obj, nil
		}
	}
	if checkClient.deleteFunc == nil {
		checkClient.deleteFunc = func(ctx context.Context, id resource.Identifier, opts resource.DeleteOptions) error {
			return nil
		}
	}
	if checkClient.patchFunc == nil {
		checkClient.patchFunc = func(ctx context.Context, id resource.Identifier, patch resource.PatchRequest, opts resource.PatchOptions, into resource.Object) error {
			return nil
		}
	}
	if typesClient.listFunc == nil {
		typesClient.listFunc = func(ctx context.Context, namespace string, options resource.ListOptions) (resource.ListObject, error) {
			return &advisorv0alpha1.CheckTypeList{Items: []advisorv0alpha1.CheckType{}}, nil
		}
	}
	return &Runner{
		checkRegistry:       checkRegistry,
		checksClient:        checkClient,
		checksMetadata:      metadataGetterFromClient(checkClient),
		typesClient:         typesClient,
		checkTypeSyncer:     &mockCheckTypeSyncer{},
		defaultEvalInterval: 5 * time.Millisecond,
		maxHistory:          defaultMaxHistory,
		log:                 &logging.NoOpLogger{},
		orgService:          nil,
		stackID:             "",
		mtNamespaceRate:     rate.Inf,
	}
}

type mockCheckTypeSyncer struct {
	syncFunc func(ctx context.Context, logger logging.Logger, namespace string) error
}

func (m *mockCheckTypeSyncer) RegisterCheckTypesInNamespace(ctx context.Context, logger logging.Logger, namespace string) error {
	if m.syncFunc != nil {
		return m.syncFunc(ctx, logger, namespace)
	}
	return nil
}
