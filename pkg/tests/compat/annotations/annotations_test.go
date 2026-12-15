package annotations

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	annotationv1 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v1beta1"
	"github.com/grafana/grafana/pkg/api/dtos"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/components/simplejson"
	annotationmodels "github.com/grafana/grafana/pkg/services/annotations"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardaccess"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/compat"
)

func TestMain(m *testing.M) {
	compat.Main(m)
}

func TestCompatSetup(t *testing.T) {
	dir := compat.Dir(t)
	client := newClient(t)
	client.createDashboard()
	editorID, err := identity.UserIdentifier(client.helper.Org1.Editor.Identity.GetID())
	require.NoError(t, err)
	client.request(http.MethodPost, "/api/dashboards/uid/"+dashboardUID+"/permissions", dtos.UpdateDashboardACLCommand{
		Items: []dtos.DashboardACLUpdateItem{{UserID: editorID, Permission: dashboardaccess.PERMISSION_EDIT}},
	}, http.StatusOK, nil)

	data, err := simplejson.NewJson([]byte(pointData))
	require.NoError(t, err)
	point := client.createPoint(initialPoint, data)
	region := client.createRegion(initialRegion)
	ids := fixtureIDs{
		Point:         point,
		Region:        region,
		PointCreated:  client.requireAnnotation(point, initialPoint).Created,
		RegionCreated: client.requireAnnotation(region, initialRegion).Created,
	}
	manifest, err := json.Marshal(ids)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(manifestPath(dir), manifest, 0o600))
}

func TestCompatUpdate(t *testing.T) {
	ids := readFixtureIDs(t)
	client := newClient(t)
	client.requireFixtures(ids, initialPoint, initialRegion)
	client.requirePointTag(initialPoint.Tags, ids.Point)

	editor := client.helper.Org1.Editor
	require.NotEqual(t, client.helper.Org1.Admin.Identity.GetUID(), editor.Identity.GetUID())
	patch := map[string]any{
		"spec": map[string]any{"text": updatedPoint.Text, "tags": updatedPoint.Tags},
	}
	pointPath := client.kubePath(annotationEditorAPIVersion) + "/" + annotationName(ids.Point)
	client.requestAs(editor, http.MethodPatch, pointPath, string(types.MergePatchType), patch, http.StatusOK, nil)
	client.requestAs(editor, http.MethodPut, legacyAnnotationPath(ids.Region), "", dtos.UpdateAnnotationsCmd{
		Text:    updatedRegion.Text,
		Time:    updatedRegion.Time,
		TimeEnd: *updatedRegion.TimeEnd,
		Tags:    updatedRegion.Tags,
	}, http.StatusOK, nil)
}

func TestCompatVerify(t *testing.T) {
	ids := readFixtureIDs(t)
	client := newClient(t)
	client.requireFixtures(ids, updatedPoint, updatedRegion)
	client.requirePointTag(updatedPoint.Tags, ids.Point)
	client.requirePointTag(initialPoint.Tags)

	query := url.Values{"dashboardUID": {dashboardUID}}
	path := fmt.Sprintf("/apis/%s/namespaces/%s/search?%s", annotationAPIVersion, client.namespace, query.Encode())
	var found annotationv1.AnnotationList
	client.request(http.MethodGet, path, nil, http.StatusOK, &found)
	require.Len(t, found.Items, 1)
	require.Equal(t, annotationName(ids.Region), found.Items[0].Name)

	client.request(http.MethodDelete, client.kubePath(annotationAPIVersion)+"/"+annotationName(ids.Point), nil, http.StatusOK, nil)
	client.request(http.MethodGet, legacyAnnotationPath(ids.Point), nil, http.StatusNotFound, nil)
	client.request(http.MethodGet, legacyAnnotationPath(ids.Region), nil, http.StatusOK, nil)
	client.request(http.MethodDelete, legacyAnnotationPath(ids.Region), nil, http.StatusOK, nil)
	client.request(http.MethodGet, client.kubePath(annotationAPIVersion)+"/"+annotationName(ids.Region), nil, http.StatusNotFound, nil)
	client.request(http.MethodDelete, client.dashboardsPath()+"/"+dashboardUID, nil, http.StatusOK, nil)
}

const (
	annotationAPIGroup         = "annotation.grafana.app"
	annotationAPIVersion       = annotationAPIGroup + "/v1beta1"
	annotationEditorAPIVersion = annotationAPIGroup + "/v0alpha1"
	dashboardAPIVersion        = "dashboard.grafana.app/v1"
	legacyPath                 = "/api/annotations"
	dashboardUID               = "compat-annotation-dashboard"
	panelID                    = int64(7)
	pointData                  = `{"source":"compatibility","detail":{"acknowledged":false,"values":[3,7]}}`
)

var (
	// The legacy SQL store exposes a point with equal start and end times.
	initialPoint = annotationv1.AnnotationSpec{
		Text:    "Compatibility org annotation",
		Time:    1740000000123,
		TimeEnd: new(int64(1740000000123)),
		Tags:    []string{"compat:point", "phase:setup"},
	}
	updatedPoint = annotationv1.AnnotationSpec{
		Text:    "Compatibility org annotation rewritten",
		Time:    initialPoint.Time,
		TimeEnd: initialPoint.TimeEnd,
		Tags:    []string{"compat:point", "phase:update"},
	}
	initialRegion = annotationv1.AnnotationSpec{
		Text:         "Compatibility panel annotation",
		Time:         1740000010234,
		TimeEnd:      new(int64(1740000012345)),
		DashboardUID: new(dashboardUID),
		PanelID:      new(panelID),
		Tags:         []string{"compat:region", "phase:setup"},
	}
	updatedRegion = annotationv1.AnnotationSpec{
		Text:         "Compatibility panel annotation rewritten",
		Time:         1740000020345,
		TimeEnd:      new(int64(1740000024567)),
		DashboardUID: new(dashboardUID),
		PanelID:      new(panelID),
		Tags:         []string{"compat:region", "phase:update"},
	}
)

func (c *annotationClient) createDashboard() {
	t := c.t
	t.Helper()
	dashboard := map[string]any{
		"apiVersion": dashboardAPIVersion,
		"kind":       "Dashboard",
		"metadata":   map[string]any{"name": dashboardUID},
		"spec": map[string]any{
			"title":         "Compatibility annotation dashboard",
			"schemaVersion": 41,
			"panels": []any{
				map[string]any{"id": panelID, "type": "text", "title": "Annotation panel"},
			},
		},
	}
	var created metav1.PartialObjectMetadata
	c.request(http.MethodPost, c.dashboardsPath(), dashboard, http.StatusCreated, &created)
	require.Equal(t, dashboardUID, created.Name)
}

func (c *annotationClient) createPoint(spec annotationv1.AnnotationSpec, data *simplejson.Json) int64 {
	c.t.Helper()
	var point struct {
		ID int64 `json:"id"`
	}
	c.request(http.MethodPost, legacyPath, dtos.PostAnnotationsCmd{
		Text: spec.Text,
		Time: spec.Time,
		Tags: spec.Tags,
		Data: data,
	}, http.StatusOK, &point)
	return point.ID
}

func (c *annotationClient) createRegion(spec annotationv1.AnnotationSpec) int64 {
	t := c.t
	t.Helper()
	var region annotationv1.Annotation
	c.request(http.MethodPost, c.kubePath(annotationAPIVersion), annotationv1.Annotation{
		TypeMeta: metav1.TypeMeta{APIVersion: annotationAPIVersion, Kind: "Annotation"},
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: "a-",
			Namespace:    c.namespace,
		},
		Spec: spec,
	}, http.StatusCreated, &region)
	id, err := strconv.ParseInt(strings.TrimPrefix(region.Name, "a-"), 10, 64)
	require.NoError(t, err)
	require.Positive(t, id)
	require.Equal(t, annotationName(id), region.Name)
	return id
}

func (c *annotationClient) requireFixtures(ids fixtureIDs, point, region annotationv1.AnnotationSpec) {
	t := c.t
	t.Helper()
	pointRow := c.requireAnnotation(ids.Point, point)
	regionRow := c.requireAnnotation(ids.Region, region)
	require.Equal(t, ids.PointCreated, pointRow.Created, "point creation timestamp")
	require.Equal(t, ids.RegionCreated, regionRow.Created, "region creation timestamp")
	data, err := json.Marshal(pointRow.Data)
	require.NoError(t, err)
	require.JSONEq(t, pointData, string(data))
}

func (c *annotationClient) requireAnnotation(id int64, want annotationv1.AnnotationSpec) annotationmodels.ItemDTO {
	t := c.t
	t.Helper()
	author := c.helper.Org1.Admin.Identity

	var legacy annotationmodels.ItemDTO
	c.request(http.MethodGet, legacyAnnotationPath(id), nil, http.StatusOK, &legacy)
	require.Equal(t, id, legacy.ID)
	require.Equal(t, author.GetIdentifier(), legacy.UserUID)
	require.Positive(t, legacy.Created)
	require.Equal(t, want.Text, legacy.Text)
	require.Equal(t, want.Time, legacy.Time)
	require.Equal(t, *want.TimeEnd, legacy.TimeEnd)
	if want.DashboardUID == nil {
		require.Empty(t, legacy.DashboardUID)
		require.Zero(t, legacy.PanelID)
	} else {
		require.Equal(t, want.DashboardUID, legacy.DashboardUID)
		require.Equal(t, *want.PanelID, legacy.PanelID)
	}
	require.ElementsMatch(t, want.Tags, legacy.Tags)

	var resource annotationv1.Annotation
	c.request(http.MethodGet, c.kubePath(annotationAPIVersion)+"/"+annotationName(id), nil, http.StatusOK, &resource)
	require.Equal(t, annotationName(id), resource.Name)
	require.Equal(t, strconv.FormatInt(id, 10), resource.Labels["grafana.app/legacyID"])
	require.Equal(t, author.GetUID(), resource.Annotations[utils.AnnoKeyCreatedBy])
	require.Equal(t, want.Text, resource.Spec.Text)
	require.Equal(t, want.Time, resource.Spec.Time)
	require.Equal(t, want.TimeEnd, resource.Spec.TimeEnd)
	require.Equal(t, want.DashboardUID, resource.Spec.DashboardUID)
	require.Equal(t, want.PanelID, resource.Spec.PanelID)
	require.ElementsMatch(t, want.Tags, resource.Spec.Tags)
	return legacy
}

func (c *annotationClient) requirePointTag(tags []string, wantIDs ...int64) {
	t := c.t
	t.Helper()
	query := url.Values{"tags": tags}
	var annotations []annotationmodels.ItemDTO
	c.request(http.MethodGet, legacyPath+"?"+query.Encode(), nil, http.StatusOK, &annotations)
	ids := make([]int64, 0, len(annotations))
	for _, annotation := range annotations {
		ids = append(ids, annotation.ID)
	}
	require.ElementsMatch(t, wantIDs, ids, "legacy annotations with tags %q", tags)
}

type fixtureIDs struct {
	Point         int64 `json:"point"`
	Region        int64 `json:"region"`
	PointCreated  int64 `json:"pointCreated"`
	RegionCreated int64 `json:"regionCreated"`
}

func readFixtureIDs(t *testing.T) fixtureIDs {
	t.Helper()
	data, err := os.ReadFile(manifestPath(compat.Dir(t))) // #nosec G304 -- controlled test directory
	require.NoError(t, err)
	var ids fixtureIDs
	require.NoError(t, json.Unmarshal(data, &ids))
	require.Positive(t, ids.Point)
	require.Positive(t, ids.Region)
	require.NotEqual(t, ids.Point, ids.Region)
	require.Positive(t, ids.PointCreated)
	require.Positive(t, ids.RegionCreated)
	return ids
}

func manifestPath(dir string) string {
	return filepath.Join(dir, "annotations.json")
}

func annotationName(id int64) string {
	return fmt.Sprintf("a-%d", id)
}

func legacyAnnotationPath(id int64) string {
	return fmt.Sprintf("%s/%d", legacyPath, id)
}

type annotationClient struct {
	t         *testing.T
	helper    *apis.K8sTestHelper
	namespace string
}

func newClient(t *testing.T) *annotationClient {
	t.Helper()
	t.Setenv("GF_ANNOTATIONS_APP_PLATFORM_ENABLED", "true")
	t.Setenv("GF_ANNOTATIONS_APP_PLATFORM_STORE_BACKEND", "legacy-sql")
	h := compat.NewHelper(t)
	return &annotationClient{
		t:         t,
		helper:    h,
		namespace: h.Namespacer(h.Org1.Admin.Identity.GetOrgID()),
	}
}

func (c *annotationClient) kubePath(apiVersion string) string {
	return fmt.Sprintf("/apis/%s/namespaces/%s/annotations", apiVersion, c.namespace)
}

func (c *annotationClient) dashboardsPath() string {
	return fmt.Sprintf("/apis/%s/namespaces/%s/dashboards", dashboardAPIVersion, c.namespace)
}

func (c *annotationClient) request(method, path string, payload any, status int, result any) {
	c.t.Helper()
	c.requestAs(c.helper.Org1.Admin, method, path, "", payload, status, result)
}

func (c *annotationClient) requestAs(user apis.User, method, path, contentType string, payload any, status int, result any) {
	t := c.t
	t.Helper()
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		require.NoError(t, err)
	}
	res := apis.DoRequest(c.helper, apis.RequestParams{
		User: user, Method: method, Path: path, Body: body, ContentType: contentType, Accept: "application/json",
	}, (*json.RawMessage)(nil))
	require.Equal(t, status, res.Response.StatusCode, "%s %s: %s", method, path, res.Body)
	if result != nil {
		require.NoError(t, json.Unmarshal(res.Body, result), "%s %s: %s", method, path, res.Body)
	}
}
