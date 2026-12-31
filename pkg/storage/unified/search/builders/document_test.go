package builders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	iam "github.com/grafana/grafana/apps/iam/pkg/apis"
	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/store/kind/dashboard"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/testsuite"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func doSnapshotTests(t *testing.T, builder resource.DocumentBuilder, kind string, key *resourcepb.ResourceKey, names []string) {
	t.Helper()

	for _, name := range names {
		key.Name = name
		prefix := fmt.Sprintf("%s-%s", kind, key.Name)
		t.Run(prefix, func(t *testing.T) {
			// nolint:gosec
			in, err := os.ReadFile(filepath.Join("testdata", "doc", prefix+".json"))
			require.NoError(t, err)

			doc, err := builder.BuildDocument(t.Context(), key, int64(1234), in)
			require.NoError(t, err)

			out, err := json.MarshalIndent(doc, "", "  ")
			require.NoError(t, err)

			outpath := filepath.Join("testdata", "doc", prefix+"-out.json")

			// nolint:gosec
			expect, _ := os.ReadFile(outpath)
			if !assert.JSONEq(t, string(expect), string(out)) {
				err = os.WriteFile(outpath, out, 0o600) // #nosec G703 -- test golden-file regeneration on controlled path
				require.NoError(t, err)
			}
		})
	}
}

// iamTestRegistry seeds a registry with the IAM kinds' fields so the
// registry-backed builders extract them, as they do in production.
func iamTestRegistry(t *testing.T) *resource.SearchFieldsRegistry {
	t.Helper()
	sel, hashes, providers, err := resource.SearchFieldsForManifests(iam.LocalManifest().ManifestData)
	require.NoError(t, err)
	return resource.NewSearchFieldsRegistry(sel, hashes, providers)
}

func TestUserDocumentBuilder(t *testing.T) {
	info, err := GetUserBuilder(iamTestRegistry(t))
	require.NoError(t, err)
	doSnapshotTests(t, info.Builder, "user", &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "iam.grafana.app",
		Resource:  "users",
	}, []string{
		"with-login-and-email",
		"with-login-only",
		"with-last-seen-at-and-role",
	})
}

func TestExternalGroupMappingDocumentBuilder(t *testing.T) {
	info, err := GetExternalGroupMappingBuilder(iamTestRegistry(t))
	require.NoError(t, err)
	doSnapshotTests(t, info.Builder, "external_group_mapping", &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "iam.grafana.app",
		Resource:  "externalgroupmappings",
	}, []string{
		"mapping-with-team-and-group",
	})
}

func TestTeamSearchBuilder(t *testing.T) {
	info, err := GetTeamSearchBuilder(iamTestRegistry(t))
	require.NoError(t, err)
	doSnapshotTests(t, info.Builder, "team", &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "iam.grafana.app",
		Resource:  "teams",
	}, []string{
		"with-email-and-external-uid",
		"with-members-and-groups",
	})
}

func TestTeamBindingSearchBuilder(t *testing.T) {
	info, err := GetTeamBindingBuilder(iamTestRegistry(t))
	require.NoError(t, err)
	doSnapshotTests(t, info.Builder, "team_binding", &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "iam.grafana.app",
		Resource:  "teambindings",
	}, []string{
		"with-team-and-user",
	})
}

func TestDashboardDocumentBuilder(t *testing.T) {
	key := &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "dashboard.grafana.app",
		Resource:  "dashboards",
	}

	info, err := DashboardBuilder(func(ctx context.Context, namespace string, blob resource.BlobSupport) (resource.DocumentBuilder, error) {
		return &DashboardDocumentBuilder{
			Namespace: namespace,
			Blob:      blob,
			Stats: map[string]map[string]int64{
				"aaa": {
					DASHBOARD_ERRORS_LAST_1_DAYS: 1,
					DASHBOARD_ERRORS_LAST_7_DAYS: 1,
				},
			},
			DatasourceLookup: dashboard.CreateDatasourceLookup([]*dashboard.DatasourceQueryResult{{
				Name: "TheDisplayName",
				Type: "my-custom-plugin",
				UID:  "DSUID",
			}}),
		}, nil
	})
	require.NoError(t, err)

	builder, err := info.Namespaced(t.Context(), key.Namespace, nil)
	require.NoError(t, err)

	doSnapshotTests(t, builder, "dashboard", key, []string{
		"aaa",
	})

	builder = resource.StandardDocumentBuilder(nil)
	doSnapshotTests(t, builder, "folder", &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "folder.grafana.app",
		Resource:  "folders",
	}, []string{
		"aaa",
		"bbb",
	})
	doSnapshotTests(t, builder, "playlist", &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "playlist.grafana.app",
		Resource:  "playlists",
	}, []string{
		"aaa",
	})
	doSnapshotTests(t, builder, "report", &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "reporting.grafana.app",
		Resource:  "reports",
	}, []string{
		"aaa",
	})
}

func TestDashboardDocumentBuilderDatasourceReferences(t *testing.T) {
	t.Setenv("GRAFANA_TEST_DB", "sqlite3")
	store := db.NewTestStore(t)
	now := time.Now()
	err := store.WithDbSession(t.Context(), func(sess *db.Session) error {
		_, err := sess.Insert([]datasources.DataSource{
			{OrgID: 1, Name: "Metrics", UID: "other-org", Type: "prometheus", Created: now, Updated: now},
			{OrgID: 2, Name: "Metrics", UID: "org-2-metrics", Type: "prometheus", Created: now, Updated: now},
		})
		return err
	})
	require.NoError(t, err)

	key := &resourcepb.ResourceKey{Namespace: "org-2", Group: "dashboard.grafana.app", Resource: "dashboards", Name: "example"}
	infos, err := All(iamTestRegistry(t), store, nil)
	require.NoError(t, err)
	idx := slices.IndexFunc(infos, func(info resource.DocumentBuilderInfo) bool {
		return info.GroupResource.Group == key.Group && info.GroupResource.Resource == key.Resource
	})
	require.NotEqual(t, -1, idx)
	builder, err := infos[idx].Namespaced(t.Context(), key.Namespace, nil)
	require.NoError(t, err)

	value := []byte(`{
		"metadata":{"name":"example","namespace":"org-2"},
		"spec":{"elements":{"p":{"kind":"Panel","spec":{"data":{"spec":{"queries":[
			{"kind":"PanelQuery","spec":{"query":{"kind":"DataQuery","group":"prometheus","datasource":{"name":"Metrics"}}}},
			{"kind":"PanelQuery","spec":{"query":{"kind":"DataQuery","group":"loki"}}}
		]}}}}}}
	}`)
	doc, err := builder.BuildDocument(t.Context(), key, 1, value)
	require.NoError(t, err)
	require.Equal(t, resource.ResourceReferences{
		{Group: "prometheus", Kind: "DataSource", Name: "org-2-metrics", Relation: "depends-on"},
	}, doc.References)
	assert.Equal(t, []string{"loki", "prometheus"}, doc.Fields[DASHBOARD_DS_TYPES])
}

func TestDashboardDocumentBuilderWithoutDatasourceTable(t *testing.T) {
	t.Setenv("GRAFANA_TEST_DB", "sqlite3")
	store := db.NewTestStore(t)
	err := store.WithDbSession(t.Context(), func(sess *db.Session) error {
		_, err := sess.Exec("DROP TABLE data_source")
		return err
	})
	require.NoError(t, err)

	key := &resourcepb.ResourceKey{Namespace: "stacks-13", Group: "dashboard.grafana.app", Resource: "dashboards", Name: "example"}
	infos, err := All(iamTestRegistry(t), store, nil)
	require.NoError(t, err)
	idx := slices.IndexFunc(infos, func(info resource.DocumentBuilderInfo) bool {
		return info.GroupResource.Group == key.Group && info.GroupResource.Resource == key.Resource
	})
	require.NotEqual(t, -1, idx)
	builder, err := infos[idx].Namespaced(t.Context(), key.Namespace, nil)
	require.NoError(t, err)

	value := []byte(`{
		"metadata":{"name":"example","namespace":"stacks-13"},
		"spec":{"elements":{"p":{"kind":"Panel","spec":{"data":{"spec":{"queries":[
			{"kind":"PanelQuery","spec":{"query":{"kind":"DataQuery","group":"prometheus","datasource":{"name":"prom-uid"}}}}
		]}}}}}}
	}`)
	doc, err := builder.BuildDocument(t.Context(), key, 1, value)
	require.NoError(t, err)
	require.Equal(t, resource.ResourceReferences{
		{Group: "prometheus", Kind: "DataSource", Name: "prom-uid", Relation: "depends-on"},
	}, doc.References)
	assert.Equal(t, []string{"prometheus"}, doc.Fields[DASHBOARD_DS_TYPES])
}

func TestDashboardDocumentBuilderResolvesV2DefaultDatasourceSelector(t *testing.T) {
	builder := DashboardDocumentBuilder{DatasourceLookup: dashboard.CreateDatasourceLookup([]*dashboard.DatasourceQueryResult{
		{UID: "prom-a", Name: "A Prometheus", Type: "prometheus"},
		{UID: "prom-default", Name: "Z Prometheus", Type: "prometheus", IsDefault: true},
		{UID: "loki-a", Name: "A Loki", Type: "loki"},
	})}
	key := &resourcepb.ResourceKey{Namespace: "default", Group: "dashboard.grafana.app", Resource: "dashboards", Name: "example"}
	value := []byte(`{
		"metadata":{"name":"example","namespace":"default"},
		"spec":{"elements":{"p":{"kind":"Panel","spec":{"data":{"spec":{"queries":[
			{"kind":"PanelQuery","spec":{"query":{"kind":"DataQuery","group":"prometheus","datasource":{"name":"default"}}}},
			{"kind":"PanelQuery","spec":{"query":{"kind":"DataQuery","group":"loki","datasource":{"name":"default"}}}}
		]}}}}}}
	}`)
	doc, err := builder.BuildDocument(t.Context(), key, 1, value)
	require.NoError(t, err)
	assert.ElementsMatch(t, resource.ResourceReferences{
		{Group: "prometheus", Kind: "DataSource", Name: "prom-default", Relation: "depends-on"},
		{Group: "loki", Kind: "DataSource", Name: "loki-a", Relation: "depends-on"},
	}, doc.References)
}

func TestDashboardDocumentBuilderCrossDashboardVariables(t *testing.T) {
	key := &resourcepb.ResourceKey{Namespace: "default", Group: "dashboard.grafana.app", Resource: "dashboards", Name: "example"}
	builder := &DashboardDocumentBuilder{DatasourceLookup: dashboard.CreateDatasourceLookup(nil)}

	for _, tc := range []struct {
		folder, annotation string
		expected           any
	}{
		{"", `{"global":["region","env"],"folder":["team","env"]}`, []string{"env", "own:cluster", "region", "team"}},
		{"general", `{"global":["env"]}`, []string{"env", "own:cluster"}},
		{"a", `{"global":["region","env"],"folder":["team","env"]}`, []string{"a/env", "a/region", "a/team", "env", "own:cluster", "region", "team"}},
		{"a", `{"global":"all","folder":["env"]}`, []string{"a/all:global", "a/env", "all:global", "env", "own:cluster"}},
		{"a", `{"folder":"all"}`, []string{"a/all:folder", "all:folder", "own:cluster"}},
		{"a", `{"global":["cluster","env"],"values":{"region":{}}}`, []string{"a/env", "env", "own:cluster"}},
		{"a", `{"global":["cluster"]}`, nil},
		{"a", ``, nil},
		{"a", `{"global":"none","folder":[]}`, nil},
		{"a", `{"global":["env"]`, nil},
		{"a", `["env"]`, nil},
		{"a", `{"global":"some","folder":["env"]}`, nil},
		{"a", `{"global":["env"],"folder":null}`, nil},
		{"a", `{"global":["env"],"folder":[1]}`, nil},
	} {
		t.Run(tc.folder+tc.annotation, func(t *testing.T) {
			value := fmt.Appendf(nil, `{
				"apiVersion":"dashboard.grafana.app/v2beta1","kind":"Dashboard",
				"metadata":{"name":"example","namespace":"default","annotations":{"grafana.app/folder":%q,%q:%q}},
				"spec":{"title":"example","variables":[{"kind":"CustomVariable","spec":{"name":"cluster"}}]}
			}`, tc.folder, utils.AnnoKeyUseCrossDashboardVariables, tc.annotation)
			doc, err := builder.BuildDocument(t.Context(), key, 1, value)
			require.NoError(t, err)
			assert.Equal(t, tc.expected, doc.Fields[DASHBOARD_CROSS_DASHBOARD_VARIABLES])
		})
	}
}

func TestDashboardDocumentBuilderStoredSurrogateEscapes(t *testing.T) {
	key := &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "dashboard.grafana.app",
		Resource:  "dashboards",
		Name:      "surrogates",
	}
	builder := &DashboardDocumentBuilder{DatasourceLookup: dashboard.CreateDatasourceLookup(nil)}
	// Keep the stored bytes intact: unmarshaling and marshaling first would replace the escapes.
	value := []byte(`{"apiVersion":"dashboard.grafana.app/v1beta1","kind":"Dashboard","metadata":{"name":"surrogates","namespace":"default"},"spec":{"title":"before \uD800 after","description":"low \uDC00","tags":["pair \uD83D\uDE00"],"panels":[{"title":"panel \uD800","type":"text"}],"ignored":{"text":"\uD800"}}}`)
	doc, err := builder.BuildDocument(t.Context(), key, 1, value)
	require.NoError(t, err)
	require.NotNil(t, doc)
	assert.Equal(t, "before \uFFFD after", doc.Title)
	assert.Equal(t, "low \uFFFD", doc.Description)
	assert.Equal(t, []string{"pair 😀"}, doc.Tags)
	assert.Equal(t, []string{"panel \uFFFD"}, doc.Fields[DASHBOARD_PANEL_TITLE])
}

type stalledDashboardBlob struct {
	resource.BlobSupport
	err error
}

func (b stalledDashboardBlob) GetResourceBlob(ctx context.Context, _ *resourcepb.ResourceKey, _ *utils.BlobInfo, _ bool) (*resourcepb.GetBlobResponse, error) {
	if _, ok := ctx.Deadline(); !ok {
		return nil, fmt.Errorf("missing blob read deadline")
	}
	<-ctx.Done()
	if b.err != nil {
		return nil, b.err
	}
	return nil, ctx.Err()
}

func TestDashboardDocumentBuilderBlobReadDeadline(t *testing.T) {
	for _, tc := range []struct {
		name          string
		parentTimeout time.Duration
		blobErr       error
	}{
		{name: "default deadline"},
		{name: "shorter parent deadline", parentTimeout: time.Second},
		{name: "preserves blob error", blobErr: errors.New("blob read failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				want := 30 * time.Second
				if tc.parentTimeout > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.parentTimeout)
					defer cancel()
					want = tc.parentTimeout
				}
				blob := (&utils.BlobInfo{UID: "body", Size: 1}).String()
				value := fmt.Appendf(nil, `{"metadata":{"name":"dashboard","annotations":{%q:%q}}}`, utils.AnnoKeyBlob, blob)
				builder := &DashboardDocumentBuilder{Blob: stalledDashboardBlob{err: tc.blobErr}}
				start := time.Now()
				doc, err := builder.BuildDocument(ctx, &resourcepb.ResourceKey{Name: "dashboard"}, 1, value)
				require.Nil(t, doc)
				require.ErrorIs(t, err, context.DeadlineExceeded)
				if tc.blobErr != nil {
					require.ErrorIs(t, err, tc.blobErr)
				}
				require.Equal(t, want, time.Since(start))
			})
		})
	}
}

func BenchmarkDashboardBuildDocument(b *testing.B) {
	key := &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "dashboard.grafana.app",
		Resource:  "dashboards",
		Name:      "aaa",
	}

	info, err := DashboardBuilder(func(ctx context.Context, namespace string, blob resource.BlobSupport) (resource.DocumentBuilder, error) {
		return &DashboardDocumentBuilder{
			Namespace:        namespace,
			Blob:             blob,
			DatasourceLookup: dashboard.CreateDatasourceLookup([]*dashboard.DatasourceQueryResult{{}}),
		}, nil
	})
	require.NoError(b, err)

	builder, err := info.Namespaced(b.Context(), key.Namespace, nil)
	require.NoError(b, err)

	data, err := os.ReadFile(filepath.Join("testdata", "doc", "dashboard-aaa.json"))
	require.NoError(b, err)

	b.ResetTimer()
	b.ReportAllocs()
	for b.Loop() {
		_, err := builder.BuildDocument(b.Context(), key, 1234, data)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func TestBuildSelectableFields(t *testing.T) {
	tb := &iamv0.TeamBinding{}
	tb.Spec.Subject.Name = "subject name"
	tb.Spec.TeamRef.Name = "teamref name"
	tb.Spec.External = true

	expected := map[string]string{
		"spec.subject.name": "subject name",
		"spec.teamRef.name": "teamref name",
		"spec.external":     "true",
	}

	res, err := BuildSelectableFields(tb, iamv0.TeamBindingKind())
	require.NoError(t, err)
	require.Equal(t, expected, res)

	// Test passing mixed type and kind.
	user := &iamv0.User{}
	_, err = BuildSelectableFields(user, iamv0.TeamBindingKind())
	require.Error(t, err)
}

func TestUserDocumentBuilder_Created(t *testing.T) {
	info, err := GetUserBuilder(iamTestRegistry(t))
	require.NoError(t, err)

	value := []byte(`{
		"apiVersion": "iam.grafana.app/v0alpha1",
		"kind": "User",
		"metadata": {
			"name": "uid-1",
			"creationTimestamp": "2024-01-02T03:04:05Z"
		},
		"spec": {"login": "jdoe", "email": "jdoe@example.com", "role": "Admin"}
	}`)

	doc, err := info.Builder.BuildDocument(t.Context(),
		&resourcepb.ResourceKey{Namespace: "default", Group: "iam.grafana.app", Resource: "users", Name: "uid-1"},
		1, value)
	require.NoError(t, err)

	// The creation timestamp is carried on the standard created field.
	assert.Equal(t, time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC).UnixMilli(), doc.Created)
}
