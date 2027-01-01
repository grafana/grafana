package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimachineryvalidation "k8s.io/apimachinery/pkg/api/validation"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func TestCascadeDeleteFinalizer(t *testing.T) {
	require.Equal(t, "folder.grafana.app/controller-cascade-delete", CascadeDeleteFinalizer)
	require.Empty(t, apimachineryvalidation.ValidateFinalizerName(CascadeDeleteFinalizer, field.NewPath("metadata", "finalizers")))
}

func TestFolderStatusJSON(t *testing.T) {
	t.Run("empty status has no cascadeDelete", func(t *testing.T) {
		b, err := json.Marshal(NewFolder())
		require.NoError(t, err)

		var obj map[string]any
		require.NoError(t, json.Unmarshal(b, &obj))
		require.Equal(t, map[string]any{}, obj["status"])
	})

	t.Run("populated status round-trips through the codec", func(t *testing.T) {
		f := NewFolder()
		f.Name = "abc"
		f.Status.CascadeDelete = &FolderCascadeDeleteStatus{
			State:     FolderCascadeDeleteStatusStateInProgress,
			Total:     new(int64(5)),
			Remaining: new(int64(3)),
			Errors:    []string{"dashboards/d1: boom"},
			Started:   new(int64(1700000000000)),
		}

		codec := &FolderJSONCodec{}
		buf := &bytes.Buffer{}
		require.NoError(t, codec.Write(buf, f))
		require.Contains(t, buf.String(), `"state":"InProgress"`)
		require.Contains(t, buf.String(), `"started":1700000000000`)
		require.Contains(t, buf.String(), `"remaining":3`)
		require.NotContains(t, buf.String(), `"finished"`)

		decoded := NewFolder()
		require.NoError(t, codec.Read(bytes.NewReader(buf.Bytes()), decoded))
		require.Equal(t, f.Status, decoded.Status)

		s, ok := f.GetSubresource("status")
		require.True(t, ok)
		require.Equal(t, f.Status, s)
	})
}

func terminatingTestFolder(name, parent string) *Folder {
	f := NewFolder()
	f.Name = name
	if parent != "" {
		f.Annotations = map[string]string{utils.AnnoKeyFolder: parent}
	}
	return f
}

func markTerminatingLabel(f *Folder) *Folder {
	f.Labels = map[string]string{terminatingLabelKey: terminatingLabelValue}
	return f
}

func folderMeta(t *testing.T, f *Folder) utils.GrafanaMetaAccessor {
	t.Helper()
	meta, err := utils.MetaAccessor(f)
	require.NoError(t, err)
	return meta
}

func TestIsTerminating(t *testing.T) {
	now := metav1.Now()
	tests := map[string]struct {
		mutate func(f *Folder)
		want   bool
	}{
		"plain folder":      {mutate: func(*Folder) {}, want: false},
		"terminating label": {mutate: func(f *Folder) { markTerminatingLabel(f) }, want: true},
		"terminating label with another value": {mutate: func(f *Folder) {
			f.Labels = map[string]string{terminatingLabelKey: "false"}
		}, want: false},
		"deletion timestamp and cascade finalizer": {mutate: func(f *Folder) {
			f.DeletionTimestamp = &now
			f.Finalizers = []string{CascadeDeleteFinalizer}
		}, want: true},
		"deletion timestamp without the cascade finalizer": {mutate: func(f *Folder) {
			f.DeletionTimestamp = &now
			f.Finalizers = []string{"other"}
		}, want: false},
		"cascade finalizer without a deletion timestamp": {mutate: func(f *Folder) {
			f.Finalizers = []string{CascadeDeleteFinalizer}
		}, want: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := terminatingTestFolder("f", "")
			tt.mutate(f)
			require.Equal(t, tt.want, IsTerminating(folderMeta(t, f)))
		})
	}
}

func TestFindTerminating(t *testing.T) {
	// reader serves folders from tree and records the names it was asked for.
	reader := func(t *testing.T, tree map[string]*Folder, failOn string, failErr error) (FolderReader, *[]string) {
		var asked []string
		return func(_ context.Context, name string) (utils.GrafanaMetaAccessor, error) {
			asked = append(asked, name)
			if name == failOn {
				return nil, failErr
			}
			f, ok := tree[name]
			if !ok {
				return nil, errors.New("not found: " + name)
			}
			return folderMeta(t, f), nil
		}, &asked
	}
	// a (top) <- b <- c
	chain := func() map[string]*Folder {
		return map[string]*Folder{
			"a": terminatingTestFolder("a", ""),
			"b": terminatingTestFolder("b", "a"),
			"c": terminatingTestFolder("c", "b"),
		}
	}

	t.Run("start itself terminating", func(t *testing.T) {
		tree := chain()
		markTerminatingLabel(tree["c"])
		read, asked := reader(t, tree, "", nil)
		name, err := FindTerminating(t.Context(), folderMeta(t, tree["c"]), read)
		require.NoError(t, err)
		require.Equal(t, "c", name)
		require.Empty(t, *asked)
	})

	t.Run("grandparent terminating", func(t *testing.T) {
		tree := chain()
		markTerminatingLabel(tree["a"])
		read, asked := reader(t, tree, "", nil)
		name, err := FindTerminating(t.Context(), folderMeta(t, tree["c"]), read)
		require.NoError(t, err)
		require.Equal(t, "a", name)
		require.Equal(t, []string{"b", "a"}, *asked)
	})

	t.Run("nothing terminating", func(t *testing.T) {
		tree := chain()
		read, _ := reader(t, tree, "", nil)
		name, err := FindTerminating(t.Context(), folderMeta(t, tree["c"]), read)
		require.NoError(t, err)
		require.Empty(t, name)
	})

	t.Run("stops at general", func(t *testing.T) {
		tree := chain()
		tree["a"].Annotations = map[string]string{utils.AnnoKeyFolder: "general"}
		read, asked := reader(t, tree, "", nil)
		name, err := FindTerminating(t.Context(), folderMeta(t, tree["c"]), read)
		require.NoError(t, err)
		require.Empty(t, name)
		require.NotContains(t, *asked, "general")
	})

	t.Run("read error ends the walk", func(t *testing.T) {
		tree := chain()
		markTerminatingLabel(tree["a"])
		readErr := errors.New("boom")
		read, _ := reader(t, tree, "a", readErr)
		name, err := FindTerminating(t.Context(), folderMeta(t, tree["c"]), read)
		require.ErrorIs(t, err, readErr)
		require.Empty(t, name)
	})

	t.Run("cycle ends the walk", func(t *testing.T) {
		tree := map[string]*Folder{
			"b": terminatingTestFolder("b", "c"),
			"c": terminatingTestFolder("c", "b"),
		}
		read, asked := reader(t, tree, "", nil)
		name, err := FindTerminating(t.Context(), folderMeta(t, tree["c"]), read)
		require.ErrorIs(t, err, errCyclicFolderReference)
		require.Empty(t, name)
		require.Equal(t, []string{"b"}, *asked)
	})
}

func TestFindTerminatingFrom(t *testing.T) {
	a := terminatingTestFolder("a", "")
	markTerminatingLabel(a)
	tree := map[string]*Folder{"a": a, "b": terminatingTestFolder("b", "a")}
	read := func(_ context.Context, name string) (utils.GrafanaMetaAccessor, error) {
		f, ok := tree[name]
		if !ok {
			return nil, apierrors.NewNotFound(FolderResourceInfo.GroupResource(), name)
		}
		return folderMeta(t, f), nil
	}

	name, err := FindTerminatingFrom(t.Context(), "b", read)
	require.NoError(t, err)
	require.Equal(t, "a", name, "the named folder is read first, then the walk goes up")

	_, err = FindTerminatingFrom(t.Context(), "gone", read)
	require.True(t, apierrors.IsNotFound(err), "got %v", err)
}

func TestClassifyTerminatingWalkError(t *testing.T) {
	gr := FolderResourceInfo.GroupResource()
	allowed := func(t *testing.T, got error) { require.NoError(t, got) }
	for name, tt := range map[string]struct {
		err   error
		check func(t *testing.T, got error)
	}{
		"a walk that finished":  {err: nil, check: allowed},
		"a folder that is gone": {err: fmt.Errorf("reading: %w", apierrors.NewNotFound(gr, "a")), check: allowed},
		"a chain that loops":    {err: fmt.Errorf("%w at %q", errCyclicFolderReference, "a"), check: allowed},

		"a read the service identity was denied":             {err: fmt.Errorf("reading: %w", apierrors.NewForbidden(gr, "a", errors.New("storage-detail"))), check: requireDenied},
		"a read the service identity could not authenticate": {err: apierrors.NewUnauthorized("storage-detail"), check: requireDenied},

		// Anything else says nothing about whether a folder above is being deleted.
		"storage that is down":        {err: fmt.Errorf("reading: %w", apierrors.NewServiceUnavailable("storage-detail")), check: requireRetryable},
		"an internal storage error":   {err: apierrors.NewInternalError(errors.New("storage-detail")), check: requireRetryable},
		"a rate-limited read":         {err: apierrors.NewTooManyRequests("storage-detail", 1), check: requireRetryable},
		"an error without a status":   {err: errors.New("storage-detail"), check: requireRetryable},
		"a read the storage canceled": {err: fmt.Errorf("reading: %w", statusWithCode(499)), check: requireRetryable},
		"a read that timed out":       {err: statusWithCode(http.StatusRequestTimeout), check: requireRetryable},
		"a read that conflicted":      {err: apierrors.NewConflict(gr, "a", errors.New("storage-detail")), check: requireRetryable},
		"a failed precondition, as some drivers report a lock timeout": {err: apierrors.NewBadRequest("storage-detail"), check: requireRetryable},
		"a cancellation in the storage, not the request":               {err: fmt.Errorf("reading: %w", errors.Join(context.Canceled, errors.New("storage-detail"))), check: requireRetryable},
		"a deadline in the storage, not the request":                   {err: fmt.Errorf("reading: %w", context.DeadlineExceeded), check: requireRetryable},
	} {
		t.Run(name, func(t *testing.T) { tt.check(t, ClassifyTerminatingWalkError(tt.err)) })
	}
}

// statusWithCode is a status error as storage reads return them, with only a code, for codes the
// apierrors constructors do not build.
func statusWithCode(code int32) error {
	return &apierrors.StatusError{ErrStatus: metav1.Status{Status: metav1.StatusFailure, Code: code}}
}

// requireDenied checks a refused service-identity read fails the write: it says nothing about whether
// the folder is being deleted. A retry would not help, and the refusal's details are not passed on.
func requireDenied(t *testing.T, err error) {
	t.Helper()
	require.True(t, apierrors.IsInternalError(err), "got %v", err)
	_, ok := apierrors.SuggestsClientDelay(err)
	require.False(t, ok)
	require.NotContains(t, err.Error(), "storage-detail")
}

func requireRetryable(t *testing.T, err error) {
	t.Helper()
	require.True(t, apierrors.IsServiceUnavailable(err), "got %v", err)
	require.NotContains(t, err.Error(), "storage-detail", "the storage's error is not passed on")
	seconds, ok := apierrors.SuggestsClientDelay(err)
	require.True(t, ok, "clients only retry a 503 that suggests a delay")
	require.Positive(t, seconds)
}

func TestNewTerminatingError(t *testing.T) {
	gr := schema.GroupResource{Group: "dashboard.grafana.app", Resource: "dashboards"}
	requireCause := func(t *testing.T, err error) {
		t.Helper()
		var status apierrors.APIStatus
		require.ErrorAs(t, err, &status)
		// No field: UIs that list causes would prefix the message with a field path, and folder
		// deletes have no such field.
		causes := status.Status().Details.Causes
		require.Len(t, causes, 1)
		require.Equal(t, CauseTypeFolderTerminating, causes[0].Type)
		require.Empty(t, causes[0].Field)
		require.Contains(t, causes[0].Message, "being deleted")
	}

	t.Run("the folder itself is being deleted", func(t *testing.T) {
		err := NewTerminatingError(gr, "d1", "c", false)
		require.True(t, apierrors.IsConflict(err))
		require.ErrorContains(t, err, `folder "c" is being deleted`)
		requireCause(t, err)
	})

	t.Run("a folder above it is being deleted, which is not named", func(t *testing.T) {
		// The caller may not be able to read the folders above, so only the one written into is named.
		err := NewTerminatingError(gr, "d1", "c", true)
		require.True(t, apierrors.IsConflict(err))
		require.ErrorContains(t, err, `folder "c" is inside a folder that is being deleted`)
		requireCause(t, err)
	})
}
