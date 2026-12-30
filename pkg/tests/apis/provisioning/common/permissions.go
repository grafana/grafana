package common

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/tests/apiserver"
)

// Folder permission levels as returned/accepted by the legacy folder
// permissions API (/api/folders/{uid}/permissions).
const (
	FolderPermissionView  = 1
	FolderPermissionEdit  = 2
	FolderPermissionAdmin = 4
)

// RolePermission is a built-in role → permission level pair for the legacy
// folder permissions API.
type RolePermission struct {
	Role       string
	Permission int
}

// SetFolderPermissions replaces the folder's ACL with the given role-based
// entries via the legacy folder permissions API and asserts the request
// succeeds.
func SetFolderPermissions(t *testing.T, helper *ProvisioningTestHelper, folderUID string, items ...RolePermission) {
	t.Helper()
	entries := make([]map[string]interface{}, 0, len(items))
	for _, item := range items {
		entries = append(entries, map[string]interface{}{
			"role":       item.Role,
			"permission": item.Permission,
		})
	}
	path := fmt.Sprintf("/api/folders/%s/permissions", folderUID)
	body := map[string]interface{}{"items": entries}
	if helper.Environment != nil {
		resp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			User: helper.Users.Admin, Method: http.MethodPost, Path: path, Body: AsJSON(body),
		}, &struct{}{})
		require.Equal(t, http.StatusOK, resp.Response.StatusCode, "%s", resp.Body)
		return
	}
	_, code, err := PostHelper(t, *helper.K8sTestHelper, path, body, helper.Org1.Admin)
	require.NoError(t, err, "setting permissions on folder %q should succeed", folderUID)
	require.Equal(t, http.StatusOK, code)
}

// RequireRolePermissionSetEqual asserts that the set of (role → permission)
// mappings is identical between want and got. Entry ordering and non-role
// fields (which may legitimately change after a move, such as internal
// parent-folder references) are ignored.
func RequireRolePermissionSetEqual(t *testing.T, want, got []interface{}) {
	t.Helper()
	extractRoleMap := func(perms []interface{}) map[string]int {
		m := make(map[string]int)
		for _, p := range perms {
			entry, ok := p.(map[string]interface{})
			if !ok {
				continue
			}
			role, _ := entry["role"].(string)
			if role == "" {
				continue
			}
			level, _ := entry["permission"].(float64)
			m[role] = int(level)
		}
		return m
	}
	require.Equal(t, extractRoleMap(want), extractRoleMap(got),
		"role→permission map must be identical")
}

// RequireFolderAccessible asserts that GET /api/folders/{folderUID} returns
// HTTP 200 when performed with the supplied Basic Auth credentials. This
// exercises real authorization logic, not just the stored ACL data.
func RequireFolderAccessible(t *testing.T, helper *ProvisioningTestHelper, folderUID, login, password string) {
	t.Helper()
	client, baseURL := helper.HTTPClient(t, login+":"+password)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+"/api/folders/"+folderUID, nil)
	require.NoError(t, err)
	if helper.Environment == nil {
		req.SetBasicAuth(login, password)
	}
	resp, err := client.Do(req)
	require.NoError(t, err, "GET folder %q as user %q", folderUID, login)
	defer resp.Body.Close() //nolint:errcheck
	require.Equal(t, http.StatusOK, resp.StatusCode,
		"folder %q should be accessible to %q", folderUID, login)
}

// FolderPermissions fetches the managed ACL entries for a folder via the legacy
// folder permissions API using admin credentials. It fails the test if the
// request does not return 200. The entries are returned as decoded JSON objects
// (the endpoint returns more fields than the assertions here inspect).
func FolderPermissions(t *testing.T, helper *ProvisioningTestHelper, folderUID string) []interface{} {
	t.Helper()
	client, baseURL := helper.HTTPClient(t, "admin:admin")
	perms, code, err := fetchFolderPermissions(t.Context(), client, baseURL, folderUID, helper.Environment == nil)
	require.NoError(t, err, "GET folder permissions for %q", folderUID)
	require.Equal(t, http.StatusOK, code, "unexpected status from permissions endpoint for %q", folderUID)
	return perms
}

// RequirePermissionContainsRole asserts that perms contains at least one entry
// matching the given built-in role and numeric permission level.
func RequirePermissionContainsRole(t *testing.T, perms []interface{}, role string, permission int) {
	t.Helper()
	require.Truef(t, permissionsContainRole(perms, role, permission),
		"expected role=%q permission=%d in ACL entries; got: %v", role, permission, perms)
}

// RequirePermissionLacksRole asserts that perms contains NO entry matching the
// given built-in role and numeric permission level.
func RequirePermissionLacksRole(t *testing.T, perms []interface{}, role string, permission int) {
	t.Helper()
	require.Falsef(t, permissionsContainRole(perms, role, permission),
		"did not expect role=%q permission=%d in ACL entries; got: %v", role, permission, perms)
}

// RequireDefaultRootFolderPermissions asserts that a root folder carries the
// default role-based permissions granted on creation: Editor → Edit and
// Viewer → View. It waits because permissions are applied asynchronously after
// the folder is created. The creator-admin grant depends on the caller identity
// type and is intentionally not asserted here.
func RequireDefaultRootFolderPermissions(t *testing.T, helper *ProvisioningTestHelper, folderUID string) {
	t.Helper()
	client, baseURL := helper.HTTPClient(t, "admin:admin")
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		perms, code, err := fetchFolderPermissions(t.Context(), client, baseURL, folderUID, helper.Environment == nil)
		if !assert.NoError(c, err, "GET folder permissions for %q", folderUID) {
			return
		}
		if !assert.Equal(c, http.StatusOK, code, "unexpected status for %q", folderUID) {
			return
		}
		assert.Truef(c, permissionsContainRole(perms, "Editor", FolderPermissionEdit),
			"expected Editor→Edit in ACL for %q; got: %v", folderUID, perms)
		assert.Truef(c, permissionsContainRole(perms, "Viewer", FolderPermissionView),
			"expected Viewer→View in ACL for %q; got: %v", folderUID, perms)
	}, 30*time.Second, 100*time.Millisecond,
		"root folder %q should have default Editor/Viewer permissions", folderUID)
}

// RequireNoDefaultRootFolderPermissions asserts that a folder was NOT granted
// the root-level default permissions. Default Editor/Viewer grants are applied
// only to root folders (empty parent); nested folders inherit access from their
// parent and carry no explicit default ACL. The GET endpoint returns a folder's
// own managed ACL entries (not inherited ones), so the defaults must be absent.
//
// The caller must have already confirmed the folder exists (e.g. via a folder
// wait helper): default permissions are never set on nested folders, so once the
// folder is present a single read is authoritative.
func RequireNoDefaultRootFolderPermissions(t *testing.T, helper *ProvisioningTestHelper, folderUID string) {
	t.Helper()
	perms := FolderPermissions(t, helper, folderUID)
	RequirePermissionLacksRole(t, perms, "Editor", FolderPermissionEdit)
	RequirePermissionLacksRole(t, perms, "Viewer", FolderPermissionView)
}

// fetchFolderPermissions performs the raw GET against the legacy folder permissions API.
func fetchFolderPermissions(ctx context.Context, client *http.Client, baseURL, folderUID string, legacy bool) ([]interface{}, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/folders/"+folderUID+"/permissions", nil)
	if err != nil {
		return nil, 0, err
	}
	if legacy {
		req.SetBasicAuth("admin", "admin")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, nil
	}
	var perms []interface{}
	if err := json.NewDecoder(resp.Body).Decode(&perms); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("decode permissions response for %q: %w", folderUID, err)
	}
	return perms, resp.StatusCode, nil
}

// permissionsContainRole reports whether perms has an entry matching the given
// built-in role and numeric permission level. JSON numbers decode as float64.
func permissionsContainRole(perms []interface{}, role string, permission int) bool {
	for _, p := range perms {
		entry, ok := p.(map[string]interface{})
		if !ok {
			continue
		}
		r, _ := entry["role"].(string)
		level, _ := entry["permission"].(float64)
		if r == role && int(level) == permission {
			return true
		}
	}
	return false
}
