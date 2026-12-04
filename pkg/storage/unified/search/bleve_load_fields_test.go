package search

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestBleveLoadFields(t *testing.T) {
	withVerbs := &resourcepb.ResourceSearchRequest{AccessVerbs: []string{"get"}}
	require.Equal(t, []string{"*"}, bleveLoadFields([]string{resource.SEARCH_FIELD_TITLE, resource.SEARCH_FIELD_ALL_FIELDS}, withVerbs))
	require.Equal(t,
		[]string{resource.SEARCH_FIELD_TITLE, resource.SEARCH_FIELD_RV_STRING, resource.SEARCH_FIELD_FOLDER},
		bleveLoadFields([]string{resource.SEARCH_FIELD_TITLE}, withVerbs))
	require.Equal(t,
		[]string{resource.SEARCH_FIELD_TITLE, resource.SEARCH_FIELD_RV_STRING},
		bleveLoadFields([]string{resource.SEARCH_FIELD_TITLE}, &resourcepb.ResourceSearchRequest{}))
}
