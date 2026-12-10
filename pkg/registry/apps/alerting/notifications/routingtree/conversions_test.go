package routingtree

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/fields"

	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
)

func TestConvertToK8sResourcesFieldSelector(t *testing.T) {
	routes := v1.ManagedRoutes{
		{ResourceMetadata: v1.ResourceMetadata{UID: "uid-1"}, Receiver: "receiver"},
		{ResourceMetadata: v1.ResourceMetadata{UID: "uid-2"}, Receiver: "receiver"},
	}
	namespacer := func(int64) string { return "default" }

	testCases := []struct {
		name     string
		selector fields.Selector
		expected []string
	}{
		{name: "nil selector", selector: nil, expected: []string{"uid-1", "uid-2"}},
		{name: "empty selector", selector: fields.Everything(), expected: []string{"uid-1", "uid-2"}},
		{name: "metadata.name equals", selector: fields.ParseSelectorOrDie("metadata.name=uid-1"), expected: []string{"uid-1"}},
		{name: "metadata.name not equals", selector: fields.ParseSelectorOrDie("metadata.name!=uid-1"), expected: []string{"uid-2"}},
		{name: "metadata.namespace matches", selector: fields.ParseSelectorOrDie("metadata.namespace=default"), expected: []string{"uid-1", "uid-2"}},
		{name: "metadata.namespace does not match", selector: fields.ParseSelectorOrDie("metadata.namespace=other"), expected: []string{}},
		{name: "conflicting requirements", selector: fields.ParseSelectorOrDie("metadata.name=uid-1,metadata.namespace=other"), expected: []string{}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			list, err := ConvertToK8sResources(1, routes, namespacer, nil, tc.selector)
			require.NoError(t, err)
			names := make([]string, 0, len(list.Items))
			for _, item := range list.Items {
				names = append(names, item.Name)
			}
			require.Equal(t, tc.expected, names)
		})
	}
}
