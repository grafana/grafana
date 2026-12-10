package v2alpha1

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

func gridItem(name string) DashboardGridLayoutItemKind {
	return DashboardGridLayoutItemKind{
		Kind: "GridLayoutItem",
		Spec: DashboardGridLayoutItemSpec{
			Element: DashboardElementReference{Kind: "ElementReference", Name: name},
		},
	}
}

func autoGridItem(name string) DashboardAutoGridLayoutItemKind {
	return DashboardAutoGridLayoutItemKind{
		Kind: "AutoGridLayoutItem",
		Spec: DashboardAutoGridLayoutItemSpec{
			Element: DashboardElementReference{Kind: "ElementReference", Name: name},
		},
	}
}

func gridLayout(names ...string) *DashboardGridLayoutKind {
	items := make([]DashboardGridLayoutItemKind, 0, len(names))
	for _, n := range names {
		items = append(items, gridItem(n))
	}
	return &DashboardGridLayoutKind{Kind: "GridLayout", Spec: DashboardGridLayoutSpec{Items: items}}
}

func tab(layout DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind) DashboardTabsLayoutTabKind {
	return DashboardTabsLayoutTabKind{Kind: "TabsLayoutTab", Spec: DashboardTabsLayoutTabSpec{Layout: layout}}
}

func row(layout DashboardGridLayoutKindOrAutoGridLayoutKindOrTabsLayoutKindOrRowsLayoutKind) DashboardRowsLayoutRowKind {
	return DashboardRowsLayoutRowKind{Kind: "RowsLayoutRow", Spec: DashboardRowsLayoutRowSpec{Layout: layout}}
}

func TestValidateUniqueElementReferences(t *testing.T) {
	tests := []struct {
		name         string
		layout       DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind
		expectedPath string
		firstPath    string
	}{
		{
			name: "distinct references across tabs, rows and grids",
			layout: DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{
				TabsLayoutKind: &DashboardTabsLayoutKind{Kind: "TabsLayout", Spec: DashboardTabsLayoutSpec{Tabs: []DashboardTabsLayoutTabKind{
					tab(DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{GridLayoutKind: gridLayout("panel-1", "panel-2")}),
					tab(DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{
						RowsLayoutKind: &DashboardRowsLayoutKind{Kind: "RowsLayout", Spec: DashboardRowsLayoutSpec{Rows: []DashboardRowsLayoutRowKind{
							row(DashboardGridLayoutKindOrAutoGridLayoutKindOrTabsLayoutKindOrRowsLayoutKind{GridLayoutKind: gridLayout("panel-3")}),
						}}},
					}),
				}}},
			},
		},
		{
			name: "duplicate inside one grid",
			layout: DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{
				GridLayoutKind: gridLayout("panel-1", "panel-2", "panel-1"),
			},
			expectedPath: "spec.layout.spec.items[2].spec.element.name",
			firstPath:    "spec.layout.spec.items[0].spec.element.name",
		},
		{
			name: "duplicate inside one auto grid",
			layout: DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{
				AutoGridLayoutKind: &DashboardAutoGridLayoutKind{Kind: "AutoGridLayout", Spec: DashboardAutoGridLayoutSpec{Items: []DashboardAutoGridLayoutItemKind{
					autoGridItem("panel-1"), autoGridItem("panel-1"),
				}}},
			},
			expectedPath: "spec.layout.spec.items[1].spec.element.name",
			firstPath:    "spec.layout.spec.items[0].spec.element.name",
		},
		{
			name: "duplicate across two tabs",
			layout: DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{
				TabsLayoutKind: &DashboardTabsLayoutKind{Kind: "TabsLayout", Spec: DashboardTabsLayoutSpec{Tabs: []DashboardTabsLayoutTabKind{
					tab(DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{GridLayoutKind: gridLayout("panel-1")}),
					tab(DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{GridLayoutKind: gridLayout("panel-1")}),
				}}},
			},
			expectedPath: "spec.layout.spec.tabs[1].spec.layout.spec.items[0].spec.element.name",
			firstPath:    "spec.layout.spec.tabs[0].spec.layout.spec.items[0].spec.element.name",
		},
		{
			name: "duplicate in rows nested inside tabs",
			layout: DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{
				TabsLayoutKind: &DashboardTabsLayoutKind{Kind: "TabsLayout", Spec: DashboardTabsLayoutSpec{Tabs: []DashboardTabsLayoutTabKind{
					tab(DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{
						RowsLayoutKind: &DashboardRowsLayoutKind{Kind: "RowsLayout", Spec: DashboardRowsLayoutSpec{Rows: []DashboardRowsLayoutRowKind{
							row(DashboardGridLayoutKindOrAutoGridLayoutKindOrTabsLayoutKindOrRowsLayoutKind{GridLayoutKind: gridLayout("panel-1")}),
							row(DashboardGridLayoutKindOrAutoGridLayoutKindOrTabsLayoutKindOrRowsLayoutKind{GridLayoutKind: gridLayout("panel-2", "panel-1")}),
						}}},
					}),
				}}},
			},
			expectedPath: "spec.layout.spec.tabs[0].spec.layout.spec.rows[1].spec.layout.spec.items[1].spec.element.name",
			firstPath:    "spec.layout.spec.tabs[0].spec.layout.spec.rows[0].spec.layout.spec.items[0].spec.element.name",
		},
		{
			name: "duplicate in tabs nested inside rows",
			layout: DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{
				RowsLayoutKind: &DashboardRowsLayoutKind{Kind: "RowsLayout", Spec: DashboardRowsLayoutSpec{Rows: []DashboardRowsLayoutRowKind{
					row(DashboardGridLayoutKindOrAutoGridLayoutKindOrTabsLayoutKindOrRowsLayoutKind{
						TabsLayoutKind: &DashboardTabsLayoutKind{Kind: "TabsLayout", Spec: DashboardTabsLayoutSpec{Tabs: []DashboardTabsLayoutTabKind{
							tab(DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{GridLayoutKind: gridLayout("panel-1")}),
							tab(DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{GridLayoutKind: gridLayout("panel-2", "panel-1")}),
						}}},
					}),
				}}},
			},
			expectedPath: "spec.layout.spec.rows[0].spec.layout.spec.tabs[1].spec.layout.spec.items[1].spec.element.name",
			firstPath:    "spec.layout.spec.rows[0].spec.layout.spec.tabs[0].spec.layout.spec.items[0].spec.element.name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := validateUniqueElementReferences(tt.layout)
			if tt.expectedPath == "" {
				assert.Empty(t, errs)
				return
			}
			require.Len(t, errs, 1)
			assert.Equal(t, field.ErrorTypeDuplicate, errs[0].Type)
			assert.Equal(t, tt.expectedPath, errs[0].Field)
			assert.Equal(t, "panel-1", errs[0].BadValue)
			assert.Contains(t, errs[0].Detail, tt.firstPath)
		})
	}
}

func TestValidateDashboardSpecRejectsDuplicateElementReferences(t *testing.T) {
	newDashboard := func(secondTabElement string) *Dashboard {
		spec := NewDashboardSpec()
		spec.Title = "Duplicate references"
		spec.Layout = DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{
			TabsLayoutKind: &DashboardTabsLayoutKind{Kind: "TabsLayout", Spec: DashboardTabsLayoutSpec{Tabs: []DashboardTabsLayoutTabKind{
				tab(DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{GridLayoutKind: gridLayout("panel-1")}),
				tab(DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{GridLayoutKind: gridLayout(secondTabElement)}),
			}}},
		}
		return &Dashboard{Spec: *spec}
	}

	assert.Empty(t, ValidateDashboardSpec(newDashboard("panel-2")))

	errs := ValidateDashboardSpec(newDashboard("panel-1"))
	require.Len(t, errs, 1)
	assert.Equal(t, field.ErrorTypeDuplicate, errs[0].Type)
	assert.Equal(t, "spec.layout.spec.tabs[1].spec.layout.spec.items[0].spec.element.name", errs[0].Field)

	// A nil slice marshals as null, which CUE rejects and the validator then ignores.
	// The duplicate check must still run when every CUE error is ignored.
	withNilLinks := newDashboard("panel-1")
	withNilLinks.Spec.Links = nil
	errs = ValidateDashboardSpec(withNilLinks)
	require.Len(t, errs, 1)
	assert.Equal(t, field.ErrorTypeDuplicate, errs[0].Type)
}

func TestValidateUniqueElementReferencesReportsEachExtraReference(t *testing.T) {
	errs := validateUniqueElementReferences(DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{
		GridLayoutKind: gridLayout("panel-1", "panel-1", "panel-1"),
	})
	require.Len(t, errs, 2)
	assert.Equal(t, "spec.layout.spec.items[1].spec.element.name", errs[0].Field)
	assert.Equal(t, "spec.layout.spec.items[2].spec.element.name", errs[1].Field)
	for _, err := range errs {
		assert.Contains(t, err.Detail, "spec.layout.spec.items[0].spec.element.name")
	}
}

func panelElement(id float64) DashboardElement {
	panel := NewDashboardPanelKind()
	panel.Spec.Id = id
	return DashboardElement{PanelKind: panel}
}

func libraryPanelElement(id float64) DashboardElement {
	panel := NewDashboardLibraryPanelKind()
	panel.Spec.Id = id
	return DashboardElement{LibraryPanelKind: panel}
}

func TestValidateUniquePanelIDs(t *testing.T) {
	t.Run("distinct ids", func(t *testing.T) {
		assert.Empty(t, validateUniquePanelIDs(map[string]DashboardElement{
			"a": panelElement(1),
			"b": panelElement(2),
			"c": libraryPanelElement(3),
		}))
	})

	t.Run("two panels share an id", func(t *testing.T) {
		errs := validateUniquePanelIDs(map[string]DashboardElement{
			"a": panelElement(1),
			"b": panelElement(1),
		})
		require.Len(t, errs, 1)
		assert.Equal(t, field.ErrorTypeDuplicate, errs[0].Type)
		assert.Equal(t, "spec.elements[b].spec.id", errs[0].Field)
		assert.Equal(t, float64(1), errs[0].BadValue)
		assert.Contains(t, errs[0].Detail, `element "a" already uses this id`)
	})

	t.Run("a panel and a library panel share an id", func(t *testing.T) {
		errs := validateUniquePanelIDs(map[string]DashboardElement{
			"a": panelElement(1),
			"b": libraryPanelElement(1),
		})
		require.Len(t, errs, 1)
		assert.Equal(t, "spec.elements[b].spec.id", errs[0].Field)
	})
}

func TestValidateUniqueElementsAllowsExistingDuplicates(t *testing.T) {
	spec := func(layout []string, ids map[string]float64) *DashboardSpec {
		s := NewDashboardSpec()
		s.Layout = DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{GridLayoutKind: gridLayout(layout...)}
		for name, id := range ids {
			s.Elements[name] = panelElement(id)
		}
		return s
	}
	clean := spec([]string{"a", "b"}, map[string]float64{"a": 1, "b": 2})
	duplicateRef := spec([]string{"a", "a"}, map[string]float64{"a": 1, "b": 2})
	duplicateID := spec([]string{"a", "b"}, map[string]float64{"a": 1, "b": 1})

	t.Run("create rejects both kinds", func(t *testing.T) {
		assert.Len(t, validateUniqueElements(duplicateRef, nil), 1)
		assert.Len(t, validateUniqueElements(duplicateID, nil), 1)
	})

	t.Run("update keeps a duplicate the stored dashboard already has", func(t *testing.T) {
		assert.Empty(t, validateUniqueElements(duplicateRef, duplicateRef))
		assert.Empty(t, validateUniqueElements(duplicateID, duplicateID))
	})

	t.Run("update rejects a new duplicate", func(t *testing.T) {
		assert.Len(t, validateUniqueElements(duplicateRef, clean), 1)
		assert.Len(t, validateUniqueElements(duplicateID, clean), 1)
	})

	t.Run("update rejects another reference to an already repeated element", func(t *testing.T) {
		tripled := spec([]string{"a", "a", "a"}, map[string]float64{"a": 1, "b": 2})
		errs := validateUniqueElements(tripled, duplicateRef)
		require.Len(t, errs, 1)
		assert.Equal(t, "spec.layout.spec.items[2].spec.element.name", errs[0].Field)
	})

	t.Run("update rejects another element reusing an already shared id", func(t *testing.T) {
		shared := spec([]string{"a", "b", "c"}, map[string]float64{"a": 1, "b": 1, "c": 1})
		errs := validateUniqueElements(shared, duplicateID)
		require.Len(t, errs, 1)
		assert.Equal(t, "spec.elements[c].spec.id", errs[0].Field)
	})

	t.Run("update rejects a new duplicate next to an existing one", func(t *testing.T) {
		both := spec([]string{"a", "a", "b", "b"}, map[string]float64{"a": 1, "b": 2})
		errs := validateUniqueElements(both, duplicateRef)
		require.Len(t, errs, 1)
		assert.Equal(t, "b", errs[0].BadValue)
	})
}
