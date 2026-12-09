package rulesequence

import (
	"context"
	"testing"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	model "github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
)

type fakePatcher struct {
	patches []resource.PatchRequest
	err     error
}

func (f *fakePatcher) PatchInto(_ context.Context, _ resource.Identifier, patch resource.PatchRequest, _ resource.PatchOptions, _ resource.Object) error {
	f.patches = append(f.patches, patch)
	return f.err
}

func sequenceWithFinalizers(finalizers ...string) *model.RuleSequence {
	return &model.RuleSequence{ObjectMeta: metav1.ObjectMeta{
		Name: "seq", Namespace: "default", ResourceVersion: "7", Finalizers: finalizers,
	}}
}

func TestFinalizerCleanup(t *testing.T) {
	t.Run("removes legacy finalizers and keeps others", func(t *testing.T) {
		client := &fakePatcher{}
		seq := sequenceWithFinalizers("alerting.rules-rulesequences-finalizer", "other", "alerting.rules-wip")

		require.NoError(t, NewFinalizerCleanup(client).Add(t.Context(), seq))

		require.Equal(t, []resource.PatchRequest{{Operations: []resource.PatchOperation{
			{Operation: resource.PatchOpReplace, Path: "/metadata/resourceVersion", Value: "7"},
			{Operation: resource.PatchOpReplace, Path: "/metadata/finalizers", Value: []string{"other"}},
		}}}, client.patches)
	})

	t.Run("does not patch a sequence without legacy finalizers", func(t *testing.T) {
		client := &fakePatcher{}

		require.NoError(t, NewFinalizerCleanup(client).Update(t.Context(), nil, sequenceWithFinalizers("other")))

		require.Empty(t, client.patches)
	})

	t.Run("ignores a sequence that is already gone", func(t *testing.T) {
		client := &fakePatcher{err: apierrors.NewNotFound(schema.GroupResource{Resource: "rulesequences"}, "seq")}

		require.NoError(t, NewFinalizerCleanup(client).Add(t.Context(), sequenceWithFinalizers("alerting.rules-wip")))
	})

	t.Run("returns other patch errors so the informer retries", func(t *testing.T) {
		client := &fakePatcher{err: apierrors.NewConflict(schema.GroupResource{Resource: "rulesequences"}, "seq", nil)}

		err := NewFinalizerCleanup(client).Add(t.Context(), sequenceWithFinalizers("alerting.rules-wip"))
		require.True(t, apierrors.IsConflict(err), "%v", err)
	})
}
