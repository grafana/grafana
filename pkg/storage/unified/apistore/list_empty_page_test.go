package apistore

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/storage"

	"github.com/grafana/grafana/pkg/storage/unified/resourceclient"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// pagingListClient serves stored items in pages and ignores label selectors,
// like the store scan used for cross-namespace lists.
type pagingListClient struct {
	resourceclient.ResourceClient
	encrypted []bool
	calls     int
}

func (c *pagingListClient) List(_ context.Context, req *resourcepb.ListRequest, _ ...grpc.CallOption) (*resourcepb.ListResponse, error) {
	c.calls++
	start := 0
	if req.NextPageToken != "" {
		start, _ = strconv.Atoi(req.NextPageToken)
	}
	limit := int(req.Limit)
	if limit < 1 {
		limit = len(c.encrypted)
	}
	end := min(start+limit, len(c.encrypted))

	rsp := &resourcepb.ListResponse{ResourceVersion: 1000}
	for i := start; i < end; i++ {
		value := fmt.Appendf(nil, `{"apiVersion":"example.grafana.app/v1","kind":"Example","metadata":{"name":"item-%d","labels":{"encrypted":"%t"}}}`, i, c.encrypted[i])
		rsp.Items = append(rsp.Items, &resourcepb.ResourceWrapper{Value: value, ResourceVersion: int64(i + 1)})
	}
	if end < len(c.encrypted) {
		rsp.NextPageToken = strconv.Itoa(end)
	}
	return rsp, nil
}

// A label selector applied after the page is sliced must not return an empty
// page while matching items remain behind the continue token.
func TestGetListLabelSelectorDoesNotReturnEmptyPage(t *testing.T) {
	// Only the last of 5 stored items matches.
	client := &pagingListClient{encrypted: []bool{false, false, false, false, true}}
	s := testStorage(t, client)
	s.opts.RefillFilteredLists = true

	predicate := storage.SelectionPredicate{
		Label: labels.SelectorFromSet(labels.Set{"encrypted": "true"}),
		Field: fields.Everything(),
		Limit: 1,
		GetAttrs: func(obj runtime.Object) (labels.Set, fields.Set, error) {
			return obj.(*unstructured.Unstructured).GetLabels(), nil, nil
		},
	}

	list := &unstructured.UnstructuredList{}
	require.NoError(t, s.GetList(t.Context(), "ignored", storage.ListOptions{Predicate: predicate}, list))

	require.False(t, len(list.Items) == 0 && list.GetContinue() != "",
		"empty page with continue token %q after %d store calls", list.GetContinue(), client.calls)
	require.Len(t, list.Items, 1)
	require.Equal(t, "item-4", list.Items[0].GetName())
}

func TestGetListLabelSelectorRefill(t *testing.T) {
	// Matches at 1, 4 and 6; the loop must stop at the limit with a usable token.
	client := &pagingListClient{encrypted: []bool{false, true, false, false, true, false, true}}
	s := testStorage(t, client)
	s.opts.RefillFilteredLists = true
	predicate := storage.SelectionPredicate{
		Label: labels.SelectorFromSet(labels.Set{"encrypted": "true"}),
		Field: fields.Everything(),
		Limit: 2,
		GetAttrs: func(obj runtime.Object) (labels.Set, fields.Set, error) {
			return obj.(*unstructured.Unstructured).GetLabels(), nil, nil
		},
	}

	var names []string
	var pageSizes []int
	for {
		list := &unstructured.UnstructuredList{}
		require.NoError(t, s.GetList(t.Context(), "ignored", storage.ListOptions{Predicate: predicate}, list))
		require.LessOrEqual(t, len(list.Items), 2)
		pageSizes = append(pageSizes, len(list.Items))
		for _, item := range list.Items {
			names = append(names, item.GetName())
		}
		if list.GetContinue() == "" {
			break
		}
		require.NotEmpty(t, list.Items, "empty page with continue token")
		predicate.Continue = list.GetContinue()
	}
	// 3 matches in total, served as a full page of 2 and a last page of 1.
	require.Equal(t, []int{2, 1}, pageSizes)
	require.Equal(t, []string{"item-1", "item-4", "item-6"}, names)
}

func TestGetListLabelSelectorRefillDisabledByDefault(t *testing.T) {
	client := &pagingListClient{encrypted: []bool{false, false, true}}
	s := testStorage(t, client)
	predicate := storage.SelectionPredicate{
		Label: labels.SelectorFromSet(labels.Set{"encrypted": "true"}),
		Field: fields.Everything(),
		Limit: 1,
		GetAttrs: func(obj runtime.Object) (labels.Set, fields.Set, error) {
			return obj.(*unstructured.Unstructured).GetLabels(), nil, nil
		},
	}
	list := &unstructured.UnstructuredList{}
	require.NoError(t, s.GetList(t.Context(), "ignored", storage.ListOptions{Predicate: predicate}, list))
	require.Empty(t, list.Items)
	require.Equal(t, 1, client.calls)
}

func TestGetListLabelSelectorRefillMaxPages(t *testing.T) {
	client := &pagingListClient{encrypted: []bool{false, false, false, false, true}}
	s := testStorage(t, client)
	s.opts.RefillFilteredLists = true
	s.opts.RefillMaxPages = 2
	predicate := storage.SelectionPredicate{
		Label: labels.SelectorFromSet(labels.Set{"encrypted": "true"}),
		Field: fields.Everything(),
		Limit: 1,
		GetAttrs: func(obj runtime.Object) (labels.Set, fields.Set, error) {
			return obj.(*unstructured.Unstructured).GetLabels(), nil, nil
		},
	}
	list := &unstructured.UnstructuredList{}
	require.NoError(t, s.GetList(t.Context(), "ignored", storage.ListOptions{Predicate: predicate}, list))
	require.Equal(t, 2, client.calls)
	require.Empty(t, list.Items)
	require.Equal(t, "2", list.GetContinue())
}
