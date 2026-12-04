package apistore

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apiserver/pkg/storage"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestToListRequest(t *testing.T) {
	tests := []struct {
		name          string
		key           *resourcepb.ResourceKey
		opts          storage.ListOptions
		want          *resourcepb.ListRequest
		wantPredicate storage.SelectionPredicate
		wantErr       error
	}{
		{
			name: "basic list request",
			key: &resourcepb.ResourceKey{
				Group:     "test",
				Resource:  "test",
				Namespace: "default",
			},
			opts: storage.ListOptions{},
			want: &resourcepb.ListRequest{
				VersionMatchV2: 1,
				Options: &resourcepb.ListOptions{
					Key: &resourcepb.ResourceKey{
						Group:     "test",
						Resource:  "test",
						Namespace: "default",
					},
				},
			},
			wantPredicate: storage.SelectionPredicate{},
			wantErr:       nil,
		},
		{
			name: "with resource version",
			key: &resourcepb.ResourceKey{
				Group:     "test",
				Resource:  "test",
				Namespace: "default",
			},
			opts: storage.ListOptions{
				ResourceVersion: "123",
			},
			want: &resourcepb.ListRequest{
				VersionMatchV2:  1,
				ResourceVersion: 123,
				Options: &resourcepb.ListOptions{
					Key: &resourcepb.ResourceKey{
						Group:     "test",
						Resource:  "test",
						Namespace: "default",
					},
				},
			},
			wantPredicate: storage.SelectionPredicate{},
			wantErr:       nil,
		},
		{
			name: "invalid resource version",
			key: &resourcepb.ResourceKey{
				Group:     "test",
				Resource:  "test",
				Namespace: "default",
			},
			opts: storage.ListOptions{
				ResourceVersion: "invalid",
			},
			want:          nil,
			wantPredicate: storage.SelectionPredicate{},
			wantErr:       apierrors.NewBadRequest("invalid resource version: invalid"),
		},
		{
			name: "with label selector",
			key: &resourcepb.ResourceKey{
				Group:     "test",
				Resource:  "test",
				Namespace: "default",
			},
			opts: storage.ListOptions{
				Predicate: storage.SelectionPredicate{
					Label: labels.SelectorFromSet(labels.Set{"key": "value"}),
				},
			},
			want: &resourcepb.ListRequest{
				VersionMatchV2: 1,
				Options: &resourcepb.ListOptions{
					Key: &resourcepb.ResourceKey{
						Group:     "test",
						Resource:  "test",
						Namespace: "default",
					},
					Labels: []*resourcepb.Requirement{
						{
							Key:      "key",
							Operator: string(selection.Equals),
							Values:   []string{"value"},
						},
					},
				},
			},
			wantPredicate: storage.SelectionPredicate{
				Label: labels.SelectorFromSet(labels.Set{"key": "value"}),
			},
			wantErr: nil,
		},
		{
			name: "with field selector",
			key: &resourcepb.ResourceKey{
				Group:     "test",
				Resource:  "test",
				Namespace: "default",
			},
			opts: storage.ListOptions{
				Predicate: storage.SelectionPredicate{
					Label: labels.SelectorFromSet(labels.Set{"label": "A"}),
					Field: fields.SelectorFromSet(fields.Set{"field": "B"}),
				},
			},
			want: &resourcepb.ListRequest{
				VersionMatchV2: 1,
				Options: &resourcepb.ListOptions{
					Key: &resourcepb.ResourceKey{
						Group:     "test",
						Resource:  "test",
						Namespace: "default",
					},
					Labels: []*resourcepb.Requirement{
						{
							Key:      "label",
							Operator: string(selection.Equals),
							Values:   []string{"A"},
						},
					},
					Fields: []*resourcepb.Requirement{
						{
							Key:      "field",
							Operator: string(selection.Equals),
							Values:   []string{"B"},
						},
					},
				},
			},
			wantPredicate: storage.SelectionPredicate{
				Label: labels.SelectorFromSet(labels.Set{"label": "A"}),
				Field: fields.SelectorFromSet(fields.Set{"field": "B"}),
			},
			wantErr: nil,
		},
		{
			name: "with trash label",
			key: &resourcepb.ResourceKey{
				Group:     "test",
				Resource:  "test",
				Namespace: "default",
			},
			opts: storage.ListOptions{
				Predicate: storage.SelectionPredicate{
					Label: labels.SelectorFromSet(labels.Set{utils.LabelKeyGetTrash: "true"}),
				},
			},
			want: &resourcepb.ListRequest{
				VersionMatchV2: 1,
				Source:         resourcepb.ListRequest_TRASH,
				Options: &resourcepb.ListOptions{
					Labels: nil,
					Fields: nil,
					Key: &resourcepb.ResourceKey{
						Group:     "test",
						Resource:  "test",
						Namespace: "default",
					},
				},
			},
			wantPredicate: storage.Everything,
			wantErr:       nil,
		},
		{
			name: "with history label",
			key: &resourcepb.ResourceKey{
				Group:     "test",
				Resource:  "test",
				Namespace: "default",
			},
			opts: storage.ListOptions{
				Predicate: storage.SelectionPredicate{
					Label: labels.SelectorFromSet(labels.Set{utils.LabelKeyGetHistory: "true"}),
					Field: fields.SelectorFromSet(fields.Set{"metadata.name": "test-name"}),
				},
			},
			want: &resourcepb.ListRequest{
				VersionMatchV2: 1,
				Source:         resourcepb.ListRequest_HISTORY,
				Options: &resourcepb.ListOptions{
					Labels: nil,
					Fields: nil,
					Key: &resourcepb.ResourceKey{
						Group:     "test",
						Resource:  "test",
						Namespace: "default",
						Name:      "test-name",
					},
				},
			},
			wantPredicate: storage.Everything,
			wantErr:       nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotPredicate, err := toListRequest(tt.key, tt.opts, false)
			if tt.wantErr != nil {
				assert.Error(t, err)
				assert.Equal(t, tt.wantErr.Error(), err.Error())
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantPredicate, gotPredicate)
		})
	}
}

func TestToListRequestFieldsAfterDecode(t *testing.T) {
	key := &resourcepb.ResourceKey{Group: "test", Resource: "test", Namespace: "default"}
	selector, err := fields.ParseSelector("metadata.name=a,spec.foo=bar")
	require.NoError(t, err)
	opts := storage.ListOptions{Predicate: storage.SelectionPredicate{Label: labels.Everything(), Field: selector}}

	keys := func(req *resourcepb.ListRequest) []string {
		out := make([]string, 0, len(req.Options.Fields))
		for _, f := range req.Options.Fields {
			out = append(out, f.Key)
		}
		return out
	}

	req, predicate, err := toListRequest(key, opts, false)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"metadata.name", "spec.foo"}, keys(req))
	require.Equal(t, selector, predicate.Field)

	req, predicate, err = toListRequest(key, opts, true)
	require.NoError(t, err)
	require.Equal(t, []string{"metadata.name"}, keys(req), "only metadata fields reach storage")
	require.Equal(t, selector, predicate.Field, "decoded objects are still matched on every field")
}

func TestToListRequestEmptyFieldValues(t *testing.T) {
	for _, selector := range []string{"spec.foo=", "spec.foo==", "spec.foo!="} {
		t.Run(selector, func(t *testing.T) {
			field, err := fields.ParseSelector("metadata.name=a," + selector)
			require.NoError(t, err)
			opts := storage.ListOptions{Predicate: storage.SelectionPredicate{Label: labels.Everything(), Field: field}}
			req, predicate, err := toListRequest(&resourcepb.ResourceKey{}, opts, false)
			require.NoError(t, err)
			require.Equal(t, []*resourcepb.Requirement{{Key: "metadata.name", Operator: "=", Values: []string{"a"}}}, req.Options.Fields)
			require.Equal(t, field, predicate.Field, "empty comparisons must still be applied after decoding")
		})
	}
}

func TestToListRequestWhitespaceFieldValues(t *testing.T) {
	field := fields.AndSelectors(
		fields.OneTermEqualSelector("metadata.name", "a "),
		fields.OneTermEqualSelector("spec.foo", "bar "),
	)
	opts := storage.ListOptions{Predicate: storage.SelectionPredicate{Label: labels.Everything(), Field: field}}
	req, predicate, err := toListRequest(&resourcepb.ResourceKey{}, opts, false)
	require.NoError(t, err)
	require.Equal(t, []*resourcepb.Requirement{{Key: "metadata.name", Operator: "=", Values: []string{"a "}}}, req.Options.Fields,
		"a value the search adapters would trim is left to the decoded predicate")
	require.Equal(t, field, predicate.Field)
}
