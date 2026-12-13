package resources

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	authlib "github.com/grafana/authlib/types"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/converge/authz"
)

// callLog records calls from several goroutines.
type callLog struct {
	mu    sync.Mutex
	calls []string
}

func (l *callLog) add(call string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, call)
}

func (l *callLog) get() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.calls...)
}

// batchClient answers every check with allow, unless err is set, after delay.
// With block, it waits until the request's context is done, then closes done.
type batchClient struct {
	authlib.AccessClient
	allow bool
	err   error
	delay time.Duration
	block bool
	done  chan struct{}
	log   *callLog
}

func (c *batchClient) BatchCheck(ctx context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	if c.block {
		<-ctx.Done()
		if c.done != nil {
			close(c.done)
		}
		return authlib.BatchCheckResponse{}, ctx.Err()
	}
	time.Sleep(c.delay)
	c.log.add("change set")
	if c.err != nil {
		return authlib.BatchCheckResponse{}, c.err
	}
	results := make(map[string]authlib.BatchCheckResult, len(req.Checks))
	for _, check := range req.Checks {
		results[check.CorrelationID] = authlib.BatchCheckResult{Allowed: c.allow}
	}
	return authlib.BatchCheckResponse{Results: results}, nil
}

// folderAuthorizer answers the folder permission checks with err after delay,
// and AuthorizeWrite with writeErr.
type folderAuthorizer struct {
	Authorizer
	err      error
	writeErr error
	delay    time.Duration
	log      *callLog
}

func (a folderAuthorizer) check() error {
	time.Sleep(a.delay)
	a.log.add("authorizer")
	return a.err
}

func (a folderAuthorizer) AuthorizeWrite(context.Context, string) error { return a.writeErr }

func (a folderAuthorizer) AuthorizeCreateFolder(context.Context, string) error {
	return a.check()
}

func (a folderAuthorizer) AuthorizeDeleteByPath(context.Context, string) error {
	return a.check()
}

func (a folderAuthorizer) AuthorizeResource(context.Context, *ParsedResource, string) error {
	return a.check()
}

// staticSource returns cs for every request.
type staticSource struct{ cs authz.ChangeSet }

func (f staticSource) changeSet(context.Context, changeSetRequest) (authz.ChangeSet, error) {
	return f.cs, nil
}

// staticDecider allows the changes in allowed.
type staticDecider struct{ allowed map[string]bool }

func (f staticDecider) Decide(_ context.Context, _ authlib.AuthInfo, cs authz.ChangeSet) (authz.Decision, error) {
	d := authz.Decision{Results: map[string]authz.ChangeResult{}}
	for _, c := range cs.Changes {
		result := authz.ChangeResult{Allowed: f.allowed[c.ID]}
		if !result.Allowed {
			result.Reason = "denied " + c.ID
		}
		d.Results[c.ID] = result
	}
	return d, nil
}

type panickingSource struct{}

func (panickingSource) changeSet(context.Context, changeSetRequest) (authz.ChangeSet, error) {
	panic("change set")
}

var errForbidden = apierrors.NewForbidden(FolderResource.GroupResource(), "", errors.New("denied"))

type shadowTest struct {
	*producerTest
	client  *batchClient
	metrics *ChangeSetShadowMetrics
}

// newShadowTest has team/ in the root and team/new/ in team/, both stored.
func newShadowTest(t *testing.T, allow bool) *shadowTest {
	t.Helper()
	tt := &shadowTest{
		producerTest: newProducerTest(t, provisioning.SyncTargetTypeInstance, "team/", "team/new/"),
		client:       &batchClient{allow: allow},
		metrics:      NewChangeSetShadowMetrics(nil),
	}
	tt.synced(t, teamUID, "team/")
	tt.folders.folders[newUID] = inFolder(t, newManagedAncestorFolder(t, tt.cfg, newUID, "team/new/"), teamUID)
	return tt
}

func (tt *shadowTest) shadow(timeout time.Duration) *ChangeSetShadow {
	return NewChangeSetShadow(authz.NewAuthorizer(tt.client, nil), nil, tt.producerOn("", nil), tt.metrics, timeout)
}

func (tt *shadowTest) decisions(op ChangeSetOperation, current, changeSet string) float64 {
	return testutil.ToFloat64(tt.metrics.decisions.WithLabelValues(string(op), current, changeSet))
}

func (tt *shadowTest) errors(op ChangeSetOperation, reason string) float64 {
	return testutil.ToFloat64(tt.metrics.errors.WithLabelValues(string(op), reason))
}

// durations returns the number and the sum of the recorded evaluation
// durations of op.
func durations(t *testing.T, metrics *ChangeSetShadowMetrics, op ChangeSetOperation) (uint64, float64) {
	t.Helper()
	m := &dto.Metric{}
	require.NoError(t, metrics.duration.WithLabelValues(string(op)).(prometheus.Metric).Write(m))
	return m.GetHistogram().GetSampleCount(), m.GetHistogram().GetSampleSum()
}

const otherFolder = "team/other/"

// checkCreateFolder starts the change set of a folder create through
// authorizer, then checks the create, as DualReadWriter.CreateFolder does.
func checkCreateFolder(ctx context.Context, authorizer Authorizer) error {
	run := authorizer.(changeSetStarter).startChangeSet(ctx, changeSetRequest{operation: ChangeSetCreateFolder, path: otherFolder})
	defer run.stop()
	if err := authorizer.AuthorizeCreateFolder(ctx, otherFolder); err != nil {
		return err
	}
	run.passed(ctx)
	return nil
}

func moveRequest() changeSetRequest {
	return changeSetRequest{operation: ChangeSetMoveFile, path: "team/new/dash.json", originalPath: "team/dash.json"}
}

func TestChangeSetShadow_Compare(t *testing.T) {
	t.Run("both allow", func(t *testing.T) {
		tt := newShadowTest(t, true)
		require.NoError(t, checkCreateFolder(callerContext(t), tt.shadow(time.Second).Authorizer(folderAuthorizer{})))
		require.Equal(t, 1.0, tt.decisions(ChangeSetCreateFolder, "allowed", "allowed"))
		count, _ := durations(t, tt.metrics, ChangeSetCreateFolder)
		require.Equal(t, uint64(1), count)
		require.Equal(t, 1, testutil.CollectAndCount(tt.metrics.wait))
	})

	t.Run("a request with only an AuthInfo is decided", func(t *testing.T) {
		tt := newShadowTest(t, true)
		ctx := authlib.WithAuthInfo(t.Context(), &identity.StaticRequester{Type: authlib.TypeAccessPolicy, UserUID: "token", Namespace: "default"})
		_, err := identity.GetRequester(ctx)
		require.Error(t, err, "the context has no Requester")
		require.NoError(t, checkCreateFolder(ctx, tt.shadow(time.Second).Authorizer(folderAuthorizer{})))
		require.Equal(t, 1.0, tt.decisions(ChangeSetCreateFolder, "allowed", "allowed"))
		require.Equal(t, 0, testutil.CollectAndCount(tt.metrics.errors))
	})

	t.Run("one denied change denies the change set", func(t *testing.T) {
		metrics := NewChangeSetShadowMetrics(nil)
		source := staticSource{cs: authz.ChangeSet{Namespace: "default", Changes: []authz.Change{{ID: "a"}, {ID: "b"}}}}
		authorizer := NewChangeSetShadow(staticDecider{allowed: map[string]bool{"a": true}}, nil, source, metrics, time.Second).Authorizer(folderAuthorizer{})
		require.NoError(t, checkCreateFolder(callerContext(t), authorizer))
		require.Equal(t, 1.0, testutil.ToFloat64(metrics.decisions.WithLabelValues(string(ChangeSetCreateFolder), "allowed", "denied")))
	})

	t.Run("the change set denies what the authorizer allows", func(t *testing.T) {
		tt := newShadowTest(t, false)
		require.NoError(t, checkCreateFolder(callerContext(t), tt.shadow(time.Second).Authorizer(folderAuthorizer{})))
		require.Equal(t, 1.0, tt.decisions(ChangeSetCreateFolder, "allowed", "denied"))
	})

	t.Run("a forbidden permission check is the authorizer's decision, returned as it is", func(t *testing.T) {
		tt := newShadowTest(t, true)
		err := checkCreateFolder(callerContext(t), tt.shadow(time.Second).Authorizer(folderAuthorizer{err: errForbidden}))
		require.Same(t, errForbidden, err)
		require.Equal(t, 1.0, tt.decisions(ChangeSetCreateFolder, "denied", "allowed"))
	})

	t.Run("an authorizer that does not decide is not compared", func(t *testing.T) {
		tt := newShadowTest(t, true)
		failure := errors.New("unavailable")
		err := checkCreateFolder(callerContext(t), tt.shadow(time.Second).Authorizer(folderAuthorizer{err: failure}))
		require.Same(t, failure, err)
		require.Equal(t, 0, testutil.CollectAndCount(tt.metrics.decisions))
		require.Equal(t, 0, testutil.CollectAndCount(tt.metrics.errors))
	})

	t.Run("checks without a started evaluation are not compared", func(t *testing.T) {
		tt := newShadowTest(t, true)
		log := &callLog{}
		tt.client.log = log
		authorizer := tt.shadow(time.Second).Authorizer(folderAuthorizer{writeErr: errForbidden})

		require.Same(t, errForbidden, authorizer.AuthorizeWrite(callerContext(t), ""))
		require.NoError(t, authorizer.AuthorizeResource(callerContext(t), &ParsedResource{Info: &repository.FileInfo{Path: "team/dash.json"}}, utils.VerbGet))
		require.NoError(t, authorizer.AuthorizeCreateFolder(callerContext(t), otherFolder))
		require.Empty(t, log.get())
		require.Equal(t, 0, testutil.CollectAndCount(tt.metrics.decisions))
	})

	t.Run("the two checks of a file move are one decision", func(t *testing.T) {
		tt := newShadowTest(t, true)
		tt.repo.files["team/dash.json"] = dashboardFile("d1")
		tt.storeIn(t, "d1", teamUID)
		authorizer := tt.shadow(time.Second).Authorizer(folderAuthorizer{})
		ctx := callerContext(t)
		run := authorizer.(changeSetStarter).startChangeSet(ctx, moveRequest())
		defer run.stop()

		require.NoError(t, authorizer.AuthorizeResource(ctx, &ParsedResource{Info: &repository.FileInfo{Path: "team/dash.json"}}, utils.VerbDelete))
		require.NoError(t, authorizer.AuthorizeResource(ctx, &ParsedResource{Info: &repository.FileInfo{Path: "team/new/dash.json"}}, utils.VerbUpdate))
		require.Equal(t, 0, testutil.CollectAndCount(tt.metrics.decisions), "allowed checks wait for the write")
		run.passed(ctx)
		require.Equal(t, 1.0, tt.decisions(ChangeSetMoveFile, "allowed", "allowed"))
		require.Equal(t, 1, testutil.CollectAndCount(tt.metrics.decisions))
	})

	t.Run("a file move denied on the original is decided there", func(t *testing.T) {
		tt := newShadowTest(t, true)
		tt.repo.files["team/dash.json"] = dashboardFile("d1")
		tt.storeIn(t, "d1", teamUID)
		authorizer := tt.shadow(time.Second).Authorizer(folderAuthorizer{err: errForbidden})
		ctx := callerContext(t)
		run := authorizer.(changeSetStarter).startChangeSet(ctx, moveRequest())
		defer run.stop()

		err := authorizer.AuthorizeResource(ctx, &ParsedResource{Info: &repository.FileInfo{Path: "team/dash.json"}}, utils.VerbDelete)
		require.Same(t, errForbidden, err)
		require.Equal(t, 1.0, tt.decisions(ChangeSetMoveFile, "denied", "allowed"))
	})
}

func TestChangeSetShadow_Errors(t *testing.T) {
	t.Run("a failed check is counted, not compared", func(t *testing.T) {
		tt := newShadowTest(t, true)
		tt.client.err = errors.New("unavailable")
		require.NoError(t, checkCreateFolder(callerContext(t), tt.shadow(time.Second).Authorizer(folderAuthorizer{})))
		require.Equal(t, 1.0, tt.errors(ChangeSetCreateFolder, "error"))
		require.Equal(t, 0, testutil.CollectAndCount(tt.metrics.decisions))
	})

	t.Run("a check waits for the evaluation at most until its timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tt := newShadowTest(t, true)
			tt.client.block = true
			authorizer := tt.shadow(2 * time.Second).Authorizer(folderAuthorizer{})

			before := time.Now()
			require.NoError(t, checkCreateFolder(callerContext(t), authorizer))
			require.Equal(t, 2*time.Second, time.Since(before))
			require.Equal(t, 1.0, tt.errors(ChangeSetCreateFolder, "timeout"))
		})
	})

	t.Run("an evaluation that fails after its timeout is a timeout, even when the check ends later", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tt := newShadowTest(t, true)
			tt.client.delay = 3 * time.Second
			tt.client.err = errors.New("unavailable")
			authorizer := tt.shadow(2 * time.Second).Authorizer(folderAuthorizer{delay: 5 * time.Second})
			require.NoError(t, checkCreateFolder(callerContext(t), authorizer))
			require.Equal(t, 1.0, tt.errors(ChangeSetCreateFolder, "timeout"))
			require.Zero(t, tt.errors(ChangeSetCreateFolder, "error"))
		})
	})

	t.Run("an evaluation that fails before its timeout is an error, even when the check ends later", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tt := newShadowTest(t, true)
			tt.client.delay = time.Second
			tt.client.err = errors.New("unavailable")
			authorizer := tt.shadow(2 * time.Second).Authorizer(folderAuthorizer{delay: 5 * time.Second})
			require.NoError(t, checkCreateFolder(callerContext(t), authorizer))
			require.Equal(t, 1.0, tt.errors(ChangeSetCreateFolder, "error"))
			require.Zero(t, tt.errors(ChangeSetCreateFolder, "timeout"))
		})
	})

	t.Run("an evaluation that ends after its timeout is a timeout, even when the check ends later", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tt := newShadowTest(t, true)
			tt.client.delay = 3 * time.Second
			authorizer := tt.shadow(2 * time.Second).Authorizer(folderAuthorizer{delay: 5 * time.Second})
			require.NoError(t, checkCreateFolder(callerContext(t), authorizer))
			require.Equal(t, 1.0, tt.errors(ChangeSetCreateFolder, "timeout"))
			require.Equal(t, 0, testutil.CollectAndCount(tt.metrics.decisions))
		})
	})

	t.Run("an evaluation that ends before its timeout is compared, even when the check ends later", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tt := newShadowTest(t, true)
			tt.client.delay = time.Second
			authorizer := tt.shadow(2 * time.Second).Authorizer(folderAuthorizer{delay: 5 * time.Second})
			require.NoError(t, checkCreateFolder(callerContext(t), authorizer))
			require.Equal(t, 1.0, tt.decisions(ChangeSetCreateFolder, "allowed", "allowed"))
			require.Equal(t, 0, testutil.CollectAndCount(tt.metrics.errors))
		})
	})

	t.Run("an evaluation that reaches its timeout records its duration", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tt := newShadowTest(t, true)
			tt.client.block = true
			require.NoError(t, checkCreateFolder(callerContext(t), tt.shadow(2*time.Second).Authorizer(folderAuthorizer{})))
			synctest.Wait()
			count, sum := durations(t, tt.metrics, ChangeSetCreateFolder)
			require.Equal(t, uint64(1), count)
			require.Equal(t, 2.0, sum)
		})
	})

	t.Run("an evaluation that the request stops records no duration", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tt := newShadowTest(t, true)
			tt.client.block = true
			failure := errors.New("unavailable")
			require.Same(t, failure, checkCreateFolder(callerContext(t), tt.shadow(time.Minute).Authorizer(folderAuthorizer{err: failure})))
			synctest.Wait()
			count, _ := durations(t, tt.metrics, ChangeSetCreateFolder)
			require.Zero(t, count)
		})
	})

	t.Run("an evaluation that the request stops records no duration, even when it ends without an error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tt := newShadowTest(t, true)
			tt.client.delay = time.Second
			failure := errors.New("unavailable")
			require.Same(t, failure, checkCreateFolder(callerContext(t), tt.shadow(time.Minute).Authorizer(folderAuthorizer{err: failure})))
			// The evaluation ignores the cancellation and ends a second later.
			time.Sleep(2 * time.Second)
			synctest.Wait()
			count, _ := durations(t, tt.metrics, ChangeSetCreateFolder)
			require.Zero(t, count)
		})
	})

	t.Run("a panic is counted", func(t *testing.T) {
		tt := newShadowTest(t, true)
		authorizer := NewChangeSetShadow(authz.NewAuthorizer(tt.client, nil), nil, panickingSource{}, tt.metrics, time.Second).Authorizer(folderAuthorizer{})
		require.NotPanics(t, func() { require.NoError(t, checkCreateFolder(callerContext(t), authorizer)) })
		require.Equal(t, 1.0, tt.errors(ChangeSetCreateFolder, "error"))
	})

	t.Run("a request without auth info is counted", func(t *testing.T) {
		tt := newShadowTest(t, true)
		require.NoError(t, checkCreateFolder(t.Context(), tt.shadow(time.Second).Authorizer(folderAuthorizer{})))
		require.Equal(t, 1.0, tt.errors(ChangeSetCreateFolder, "error"))
	})

	t.Run("an evaluation nobody waits for stops", func(t *testing.T) {
		tt := newShadowTest(t, true)
		tt.client.block = true
		tt.client.done = make(chan struct{})
		failure := errors.New("unavailable")
		err := checkCreateFolder(callerContext(t), tt.shadow(time.Minute).Authorizer(folderAuthorizer{err: failure}))
		require.Same(t, failure, err)
		select {
		case <-tt.client.done:
		case <-time.After(10 * time.Second):
			t.Fatal("the evaluation did not stop")
		}
	})

	t.Run("a nil shadow does nothing", func(t *testing.T) {
		var s *ChangeSetShadow
		inner := folderAuthorizer{}
		require.Equal(t, Authorizer(inner), s.Authorizer(inner))
	})
}

func TestDualReadWriter_ChangeSetShadow(t *testing.T) {
	branchWrite := DualWriteOptions{Path: "team/new/", Ref: "feature", Message: "msg"}
	newDualReadWriter := func(t *testing.T, tt *shadowTest, authorizer Authorizer, log *callLog) (*DualReadWriter, *repository.MockReaderWriter) {
		rw := repository.NewMockReaderWriter(t)
		rw.EXPECT().Config().Return(tt.cfg).Maybe()
		tt.client.log = log
		return NewDualReadWriter(rw, nil, NewFolderManager(rw, nil, NewEmptyFolderTree(), FolderKind), tt.shadow(2*time.Second).Authorizer(authorizer), 0), rw
	}

	t.Run("the authorizer allows: the write happens after both decisions", func(t *testing.T) {
		tt := newShadowTest(t, false)
		log := &callLog{}
		dw, rw := newDualReadWriter(t, tt, folderAuthorizer{log: log}, log)
		rw.EXPECT().Delete(mock.Anything, "team/new/", "feature", "msg").RunAndReturn(func(context.Context, string, string, string) error {
			log.add("write")
			return nil
		}).Once()

		_, err := dw.Delete(callerContext(t), branchWrite)
		require.NoError(t, err)
		calls := log.get()
		require.ElementsMatch(t, []string{"change set", "authorizer", "write"}, calls)
		require.Equal(t, "write", calls[2])
		require.Equal(t, 1.0, tt.decisions(ChangeSetDeleteFolder, "allowed", "denied"))
	})

	t.Run("the authorizer denies: its error is returned and nothing is written", func(t *testing.T) {
		tt := newShadowTest(t, true)
		dw, _ := newDualReadWriter(t, tt, folderAuthorizer{err: errForbidden}, nil)

		_, err := dw.CreateFolder(callerContext(t), branchWrite)
		require.ErrorIs(t, err, errForbidden)
		require.Equal(t, 1.0, tt.decisions(ChangeSetCreateFolder, "denied", "allowed"))
	})

	t.Run("a failed evaluation leaves the authorizer's decision", func(t *testing.T) {
		tt := newShadowTest(t, true)
		tt.client.err = errors.New("unavailable")
		dw, rw := newDualReadWriter(t, tt, folderAuthorizer{}, nil)
		rw.EXPECT().Delete(mock.Anything, "team/new/", "feature", "msg").Return(nil).Once()

		_, err := dw.Delete(callerContext(t), branchWrite)
		require.NoError(t, err)
		require.Equal(t, 1.0, tt.errors(ChangeSetDeleteFolder, "error"))
	})

	t.Run("a check waits for the longer of the two decisions, not their sum", func(t *testing.T) {
		for name, delays := range map[string]struct{ changeSet, authorizer, want time.Duration }{
			"the change set is slower":  {changeSet: 300 * time.Millisecond, authorizer: 100 * time.Millisecond, want: 300 * time.Millisecond},
			"the authorizer is slower":  {changeSet: 100 * time.Millisecond, authorizer: 400 * time.Millisecond, want: 400 * time.Millisecond},
			"both take the same amount": {changeSet: 200 * time.Millisecond, authorizer: 200 * time.Millisecond, want: 200 * time.Millisecond},
		} {
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					tt := newShadowTest(t, true)
					tt.client.delay = delays.changeSet
					dw, _ := newDualReadWriter(t, tt, folderAuthorizer{err: errForbidden, delay: delays.authorizer}, nil)

					before := time.Now()
					_, err := dw.CreateFolder(callerContext(t), branchWrite)
					require.ErrorIs(t, err, errForbidden)
					require.Equal(t, delays.want, time.Since(before))
					require.Equal(t, 1.0, tt.decisions(ChangeSetCreateFolder, "denied", "allowed"))
				})
			})
		}
	})
}

// uncachedDecider answers every change with allowed, or with err.
type uncachedDecider struct {
	allowed bool
	err     error
}

func (f uncachedDecider) Decide(_ context.Context, _ authlib.AuthInfo, cs authz.ChangeSet) (authz.Decision, error) {
	if f.err != nil {
		return authz.Decision{}, f.err
	}
	d := authz.Decision{Results: map[string]authz.ChangeResult{}}
	for _, c := range cs.Changes {
		d.Results[c.ID] = authz.ChangeResult{Allowed: f.allowed}
	}
	return d, nil
}

// conflictSource fails every change set with err.
type conflictSource struct{ err error }

func (f conflictSource) changeSet(context.Context, changeSetRequest) (authz.ChangeSet, error) {
	return authz.ChangeSet{}, f.err
}

func TestChangeSetShadow_Denials(t *testing.T) {
	source := staticSource{cs: authz.ChangeSet{Namespace: "default", Changes: []authz.Change{{ID: "a"}}}}
	denials := func(metrics *ChangeSetShadowMetrics, uncached string) float64 {
		return testutil.ToFloat64(metrics.denials.WithLabelValues(string(ChangeSetCreateFolder), uncached))
	}

	for name, tc := range map[string]struct {
		uncached ChangeSetDecider
		want     string
	}{
		"a denial that holds without the caches":          {uncached: uncachedDecider{allowed: false}, want: "denied"},
		"a denial that the uncached decision allows":      {uncached: uncachedDecider{allowed: true}, want: "allowed"},
		"a denial whose uncached decision cannot be made": {uncached: uncachedDecider{err: errors.New("unavailable")}, want: "error"},
	} {
		t.Run(name+" is counted, and the cached decision is the one compared", func(t *testing.T) {
			metrics := NewChangeSetShadowMetrics(nil)
			authorizer := NewChangeSetShadow(staticDecider{}, tc.uncached, source, metrics, time.Second).Authorizer(folderAuthorizer{})
			require.NoError(t, checkCreateFolder(callerContext(t), authorizer))
			require.Equal(t, 1.0, testutil.ToFloat64(metrics.decisions.WithLabelValues(string(ChangeSetCreateFolder), "allowed", "denied")))
			require.Equal(t, 1.0, denials(metrics, tc.want))
			require.Equal(t, 1, testutil.CollectAndCount(metrics.denials))
		})
	}

	t.Run("an allowed change set is not decided again", func(t *testing.T) {
		metrics := NewChangeSetShadowMetrics(nil)
		authorizer := NewChangeSetShadow(staticDecider{allowed: map[string]bool{"a": true}}, uncachedDecider{err: errors.New("not expected")}, source, metrics, time.Second).Authorizer(folderAuthorizer{})
		require.NoError(t, checkCreateFolder(callerContext(t), authorizer))
		require.Equal(t, 0, testutil.CollectAndCount(metrics.denials))
	})

	t.Run("without an uncached decider nothing is counted", func(t *testing.T) {
		metrics := NewChangeSetShadowMetrics(nil)
		authorizer := NewChangeSetShadow(staticDecider{}, nil, source, metrics, time.Second).Authorizer(folderAuthorizer{})
		require.NoError(t, checkCreateFolder(callerContext(t), authorizer))
		require.Equal(t, 0, testutil.CollectAndCount(metrics.denials))
	})

	t.Run("the uncached batch checker skips the caches, per request and per item", func(t *testing.T) {
		now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
		var got []authlib.BatchCheckRequest
		checker := uncachedBatchChecker{checker: recordingBatchChecker(func(req authlib.BatchCheckRequest) { got = append(got, req) }), now: func() time.Time { return now }}
		checks := []authlib.BatchCheckItem{{CorrelationID: "c0", Verb: "create"}, {CorrelationID: "c1", Verb: "update"}}
		_, err := checker.BatchCheck(t.Context(), nil, authlib.BatchCheckRequest{Namespace: "default", Checks: checks})
		require.NoError(t, err)
		require.Equal(t, []authlib.BatchCheckRequest{{Namespace: "default", SkipCache: true, Checks: []authlib.BatchCheckItem{
			{CorrelationID: "c0", Verb: "create", FreshnessTimestamp: now},
			{CorrelationID: "c1", Verb: "update", FreshnessTimestamp: now},
		}}}, got)
		require.True(t, checks[0].FreshnessTimestamp.IsZero(), "the caller's checks are not changed")
	})
}

// recordingBatchChecker passes each request to its function and allows nothing.
type recordingBatchChecker func(authlib.BatchCheckRequest)

func (f recordingBatchChecker) BatchCheck(_ context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	f(req)
	return authlib.BatchCheckResponse{}, nil
}

func TestChangeSetShadow_Conflicts(t *testing.T) {
	for name, err := range map[string]error{
		"a folder of another manager":   fmt.Errorf("%w: %q", ErrFolderConflict, "team/"),
		"a resource of another manager": fmt.Errorf("%w: %w", ErrResourceConflict, errors.New("managed elsewhere")),
	} {
		t.Run(name+" is counted as a conflict, not as an error", func(t *testing.T) {
			metrics := NewChangeSetShadowMetrics(nil)
			authorizer := NewChangeSetShadow(staticDecider{}, nil, conflictSource{err: err}, metrics, time.Second).Authorizer(folderAuthorizer{})
			require.NoError(t, checkCreateFolder(callerContext(t), authorizer))
			require.Equal(t, 1.0, testutil.ToFloat64(metrics.errors.WithLabelValues(string(ChangeSetCreateFolder), "conflict")))
			require.Equal(t, 1, testutil.CollectAndCount(metrics.errors))
		})
	}
}
