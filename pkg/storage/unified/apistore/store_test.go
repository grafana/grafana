package apistore

import (
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apiserver/pkg/storage"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resourceclient"
)

func TestWatchRejectsInvalidListOptions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options storage.ListOptions
		want    string
	}{
		{
			name:    "invalid resource version",
			options: storage.ListOptions{ResourceVersion: "invalid"},
			want:    "invalid resource version: invalid",
		},
		{
			name: "custom field selector on trash",
			options: storage.ListOptions{Predicate: storage.SelectionPredicate{
				Label: labels.SelectorFromSet(labels.Set{utils.LabelKeyGetTrash: "true"}),
				Field: fields.OneTermEqualSelector("spec.foo", "bar"),
			}},
			want: "field selector spec.foo is not supported for trash requests",
		},
		{
			name: "metadata field selector on trash",
			options: storage.ListOptions{Predicate: storage.SelectionPredicate{
				Label: labels.SelectorFromSet(labels.Set{utils.LabelKeyGetTrash: "true"}),
				Field: fields.OneTermNotEqualSelector("metadata.name", "test"),
			}},
			want: "watch is not supported for trash requests",
		},
		{
			name: "trash without a field selector",
			options: storage.ListOptions{Predicate: storage.SelectionPredicate{
				Label: labels.SelectorFromSet(labels.Set{utils.LabelKeyGetTrash: "true"}),
			}},
			want: "watch is not supported for trash requests",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStorage(t, resourceclient.NewMockResourceClient(t))

			watcher, err := s.Watch(t.Context(), "example/test", tc.options)
			require.ErrorContains(t, err, tc.want)
			require.True(t, apierrors.IsBadRequest(err))
			require.Nil(t, watcher)
		})
	}
}
