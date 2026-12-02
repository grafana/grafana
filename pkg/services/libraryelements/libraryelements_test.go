package libraryelements

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/api/response"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	acmock "github.com/grafana/grafana/pkg/services/accesscontrol/mock"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/folder/foldertest"
	"github.com/grafana/grafana/pkg/services/libraryelements/model"
	ngrulesvc "github.com/grafana/grafana/pkg/services/ngalert/rules"
	ngprovenance "github.com/grafana/grafana/pkg/services/ngalert/store/provenance"
	ngrules "github.com/grafana/grafana/pkg/services/ngalert/store/rules"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgimpl"
	"github.com/grafana/grafana/pkg/services/publicdashboards"
	"github.com/grafana/grafana/pkg/services/quota/quotatest"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/services/supportbundles/supportbundlestest"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/services/user/userimpl"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
	"github.com/grafana/grafana/pkg/web"
)

const userInDbName = "user_in_db"
const userInDbAvatar = "/avatar/949f63d8d8631e6a689c580bc977d933a0c2d6bec94eef583b09d1da3bd1bbc4"

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegration_DeleteLibraryPanelsInFolder(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	scenarioWithPanel(t, "When an admin tries to delete a folder that contains connected library elements, it should fail",
		func(t *testing.T, sc scenarioContext) {
			sc.defaultGetDashByLP.Unset()
			sc.dashboardSvc.On("GetDashboardsByLibraryPanelUID", mock.Anything, mock.Anything, mock.Anything).Return([]*dashboards.DashboardRef{
				{UID: "connected-dash", ID: 1},
			}, nil)

			err := sc.service.DeleteLibraryElementsInFolder(sc.reqContext.Req.Context(), sc.reqContext.SignedInUser, sc.folder.UID)
			require.EqualError(t, err, model.ErrFolderHasConnectedLibraryElements.Error())
		})

	scenarioWithPanel(t, "When ConnectedDashboardsFinder isn't configured, deleting a folder with library elements should fail instead of panicking",
		func(t *testing.T, sc scenarioContext) {
			sc.service.ConnectedDashboardsFinder = nil

			err := sc.service.DeleteLibraryElementsInFolder(sc.reqContext.Req.Context(), sc.reqContext.SignedInUser, sc.folder.UID)
			require.EqualError(t, err, model.ErrConnectedDashboardsFinderNotConfigured.Error())
		})

	scenarioWithPanel(t, "When an admin tries to delete a folder uid that doesn't exist, it should fail",
		func(t *testing.T, sc scenarioContext) {
			sc.service.AccessControl = acimpl.ProvideAccessControl(featuremgmt.WithFeatures())
			sc.service.AccessControl.RegisterScopeAttributeResolver(folder.NewFolderUIDScopeResolver(sc.service.folderService))
			sc.ctx.Req = web.SetURLParams(sc.ctx.Req, map[string]string{":uid": sc.folder.UID + "xxxx"})
			resp := sc.service.deleteHandler(sc.reqContext)
			require.Equal(t, http.StatusNotFound, resp.Status())
		})

	scenarioWithPanel(t, "When an admin tries to delete a folder that contains disconnected elements, it should delete all disconnected elements too",
		func(t *testing.T, sc scenarioContext) {
			// nolint:staticcheck
			command := getCreatePanelCommand(sc.folder.ID, sc.folder.UID, "query0")
			sc.reqContext.Req.Body = mockRequestBody(command)
			resp := sc.service.createHandler(sc.reqContext)
			require.Equal(t, 200, resp.Status())

			resp = sc.service.getAllHandler(sc.reqContext)
			require.Equal(t, 200, resp.Status())
			var result libraryElementsSearch
			err := json.Unmarshal(resp.Body(), &result)
			require.NoError(t, err)
			require.NotNil(t, result.Result)
			require.Equal(t, 2, len(result.Result.Elements))

			err = sc.service.DeleteLibraryElementsInFolder(sc.reqContext.Req.Context(), sc.reqContext.SignedInUser, sc.folder.UID)
			require.NoError(t, err)
			resp = sc.service.getAllHandler(sc.reqContext)
			require.Equal(t, 200, resp.Status())
			err = json.Unmarshal(resp.Body(), &result)
			require.NoError(t, err)
			require.NotNil(t, result.Result)
			require.Equal(t, 0, len(result.Result.Elements))
		})

	scenarioWithPanel(t, "a panel arriving after discovery must have its references checked on retry", func(t *testing.T, sc scenarioContext) {
		ctx := sc.reqContext.Req.Context()
		user := sc.reqContext.SignedInUser
		original := sc.initialResult.Result.UID
		var arrived string
		sc.defaultGetDashByLP.Unset()
		sc.dashboardSvc.On("GetDashboardsByLibraryPanelUID", mock.Anything, original, user.OrgID).
			Run(func(mock.Arguments) {
				cmd := getCreatePanelCommand(sc.folder.ID, sc.folder.UID, "late arrival") //nolint:staticcheck
				panel, err := sc.service.CreateElement(ctx, user, cmd)
				require.NoError(t, err)
				arrived = panel.UID
			}).Return([]*dashboards.DashboardRef{}, nil).Once()

		cleanup := func() error { return sc.service.DeleteLibraryElementsInFolder(ctx, user, sc.folder.UID) }
		assertMembers := func(want ...string) {
			t.Helper()
			var members []string
			err := sc.sqlStore.WithDbSession(ctx, func(sess *db.Session) error {
				return sess.SQL("SELECT uid FROM library_element WHERE folder_uid=? AND org_id=?", sc.folder.UID, user.OrgID).Find(&members)
			})
			require.NoError(t, err)
			require.ElementsMatch(t, want, members)
		}
		require.Error(t, cleanup())
		assertMembers(original, arrived)
		sc.dashboardSvc.On("GetDashboardsByLibraryPanelUID", mock.Anything, original, user.OrgID).Return([]*dashboards.DashboardRef{}, nil)
		sc.dashboardSvc.On("GetDashboardsByLibraryPanelUID", mock.Anything, arrived, user.OrgID).
			Return([]*dashboards.DashboardRef{{UID: "external-dashboard"}}, nil).Once()
		require.ErrorIs(t, cleanup(), model.ErrFolderHasConnectedLibraryElements)
		assertMembers(original, arrived)
		sc.dashboardSvc.On("GetDashboardsByLibraryPanelUID", mock.Anything, arrived, user.OrgID).Return([]*dashboards.DashboardRef{}, nil)
		require.NoError(t, cleanup())
		assertMembers()
		require.NoError(t, cleanup())
	})

	scenarioWithPanel(t, "a panel moved out during its reference check survives cleanup", func(t *testing.T, sc scenarioContext) {
		ctx := sc.reqContext.Req.Context()
		id := sc.initialResult.Result.ID
		sc.defaultGetDashByLP.Unset()
		sc.dashboardSvc.On("GetDashboardsByLibraryPanelUID", mock.Anything, sc.initialResult.Result.UID, sc.user.OrgID).
			Run(func(mock.Arguments) {
				require.NoError(t, sc.sqlStore.WithDbSession(ctx, func(sess *db.Session) error {
					_, err := sess.Exec("UPDATE library_element SET folder_uid = ? WHERE id = ?", "destination", id)
					return err
				}))
			}).Return([]*dashboards.DashboardRef{}, nil).Once()
		require.NoError(t, sc.service.DeleteLibraryElementsInFolder(ctx, sc.reqContext.SignedInUser, sc.folder.UID))
		require.NoError(t, sc.sqlStore.WithDbSession(ctx, func(sess *db.Session) error {
			var parent string
			found, err := sess.SQL("SELECT folder_uid FROM library_element WHERE id = ?", id).Get(&parent)
			require.NoError(t, err)
			require.True(t, found)
			require.Equal(t, "destination", parent)
			return nil
		}))
	})

	scenarioWithPanel(t, "When an admin deletes a folder, the delete query is routed through LegacyDatabaseProvider",
		func(t *testing.T, sc scenarioContext) {
			var requestedTables []string
			spy := &dbSpy{DB: sc.service.SQLStore}
			sc.service.LegacyDatabaseProvider = func(ctx context.Context) (*legacysql.LegacyDatabaseHelper, error) {
				return &legacysql.LegacyDatabaseHelper{
					DB: spy,
					Table: func(n string) string {
						requestedTables = append(requestedTables, n) // record, but keep the query on the test DB
						return n
					},
				}, nil
			}

			err := sc.service.DeleteLibraryElementsInFolder(sc.reqContext.Req.Context(), sc.reqContext.SignedInUser, sc.folder.UID)
			require.NoError(t, err)
			require.Contains(t, requestedTables, "library_element")
			require.True(t, spy.withDbSessionCalled, "select should run on dbHelper.DB, not l.SQLStore directly")
			require.True(t, spy.withTransactionalDbSessionCalled, "delete should run on dbHelper.DB, not l.SQLStore directly")
		})

	scenarioWithPanel(t, "the routed delete attaches the requester so a context-dependent provider can resolve the target database",
		func(t *testing.T, sc scenarioContext) {
			var gotCtx context.Context
			sc.service.LegacyDatabaseProvider = func(ctx context.Context) (*legacysql.LegacyDatabaseHelper, error) {
				gotCtx = ctx
				return &legacysql.LegacyDatabaseHelper{
					DB:    sc.service.SQLStore,
					Table: func(n string) string { return n },
				}, nil
			}

			// A bare context, not sc.reqContext.Req.Context(): that one already has the requester
			// attached by test setup, which would make this pass without the fix under test.
			err := sc.service.DeleteLibraryElementsInFolder(t.Context(), sc.reqContext.SignedInUser, sc.folder.UID)
			require.NoError(t, err)

			require.NotNil(t, gotCtx, "provider should have been called")
			got, err := identity.GetRequester(gotCtx)
			require.NoError(t, err, "requester should be attached to ctx, not just passed as an argument")
			require.Same(t, sc.reqContext.SignedInUser, got)
		})

	scenarioWithPanel(t, "the routed delete does not reuse an ambient session from a different db.DB",
		func(t *testing.T, sc scenarioContext) {
			// sqlstore.startSessionOrUseExisting reuses whatever session is already on ctx
			// regardless of which db.DB created it, so a routed delete must force a fresh session
			// or it could silently run on the wrong connection.
			spy := &dbSpy{DB: sc.service.SQLStore}
			sc.service.LegacyDatabaseProvider = func(ctx context.Context) (*legacysql.LegacyDatabaseHelper, error) {
				return &legacysql.LegacyDatabaseHelper{
					DB:    spy,
					Table: func(n string) string { return n },
				}, nil
			}

			var ambientSess *db.Session
			err := sc.service.SQLStore.InTransaction(sc.reqContext.Req.Context(), func(ctx context.Context) error {
				if err := sc.service.SQLStore.WithDbSession(ctx, func(sess *db.Session) error {
					ambientSess = sess
					return nil
				}); err != nil {
					return err
				}
				return sc.service.DeleteLibraryElementsInFolder(ctx, sc.reqContext.SignedInUser, sc.folder.UID)
			})
			require.NoError(t, err)

			require.NotNil(t, ambientSess)
			require.NotNil(t, spy.lastSession)
			require.NotSame(t, ambientSess, spy.lastSession, "routed delete should not reuse the ambient session from a different db.DB")
		})

	scenarioWithPanel(t, "the default delete (no routed database) joins the caller's ambient transaction",
		func(t *testing.T, sc scenarioContext) {
			// Without a configured provider, the delete must keep participating in the caller's
			// transaction: if the caller later rolls back, the delete must roll back with it too.
			spy := &dbSpy{DB: sc.service.SQLStore}
			sc.service.SQLStore = spy

			var ambientSess *db.Session
			err := spy.InTransaction(sc.reqContext.Req.Context(), func(ctx context.Context) error {
				if err := spy.WithDbSession(ctx, func(sess *db.Session) error {
					ambientSess = sess
					return nil
				}); err != nil {
					return err
				}
				spy.lastSession = nil // setup call above also recorded a session; reset it first
				return sc.service.DeleteLibraryElementsInFolder(ctx, sc.reqContext.SignedInUser, sc.folder.UID)
			})
			require.NoError(t, err)

			require.NotNil(t, ambientSess)
			require.NotNil(t, spy.lastSession, "the target call itself must have used a session")
			require.Same(t, ambientSess, spy.lastSession, "default delete should join the caller's ambient transaction")
		})
}

func TestIntegration_DeleteLibraryElementsInFolderUnchecked(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	scenarioWithPanel(t, "refuses to run without the unchecked-delete marker, and runs once it's set",
		func(t *testing.T, sc scenarioContext) {
			orgID := sc.reqContext.GetOrgID()

			err := sc.service.DeleteLibraryElementsInFolderUnchecked(t.Context(), orgID, sc.reqContext.SignedInUser, sc.folder.UID)
			require.ErrorIs(t, err, folder.ErrUncheckedDeleteNotAuthorized)

			ctx := folder.WithUncheckedDeleteAuthorized(t.Context(), orgID, sc.reqContext.SignedInUser, []string{sc.folder.UID}, true)
			err = sc.service.DeleteLibraryElementsInFolderUnchecked(ctx, orgID, sc.reqContext.SignedInUser, sc.folder.UID)
			require.NoError(t, err)

			resp := sc.service.getAllHandler(sc.reqContext)
			require.Equal(t, 200, resp.Status())
			var result libraryElementsSearch
			require.NoError(t, json.Unmarshal(resp.Body(), &result))
			require.Equal(t, 0, len(result.Result.Elements))
		})

	scenarioWithPanel(t, "once marked, deletes elements without consulting AccessControl",
		func(t *testing.T, sc scenarioContext) {
			// noPermsUser, not sc.reqContext.SignedInUser, since the latter carries a wildcard that would mask a reintroduced permission check.
			sc.service.AccessControl = acmock.New()
			noPermsUser := &user.SignedInUser{OrgID: sc.user.OrgID}

			ctx := folder.WithUncheckedDeleteAuthorized(sc.reqContext.Req.Context(), noPermsUser.OrgID, noPermsUser, []string{sc.folder.UID}, true)
			err := sc.service.DeleteLibraryElementsInFolderUnchecked(ctx, noPermsUser.OrgID, noPermsUser, sc.folder.UID)
			require.NoError(t, err)

			var count int64
			err = sc.sqlStore.WithDbSession(sc.reqContext.Req.Context(), func(session *db.Session) error {
				_, err := session.SQL("SELECT COUNT(*) FROM library_element WHERE folder_uid=?", sc.folder.UID).Get(&count)
				return err
			})
			require.NoError(t, err)
			require.Equal(t, int64(0), count)
		})
}

// dbSpy wraps a db.DB and records whether WithDbSession/WithTransactionalDbSession were called on
// it, so a test can prove a query went through this specific connection rather than l.SQLStore.
type dbSpy struct {
	db.DB
	withDbSessionCalled              bool
	withTransactionalDbSessionCalled bool
	// lastSession is the session actually used, so a test can prove it isn't the same session
	// object as an ambient one from a different db.DB (which withoutAmbientSession forces).
	lastSession *db.Session
}

func (s *dbSpy) WithDbSession(ctx context.Context, callback sqlstore.DBTransactionFunc) error {
	s.withDbSessionCalled = true
	return s.DB.WithDbSession(ctx, func(sess *db.Session) error {
		s.lastSession = sess
		return callback(sess)
	})
}

func (s *dbSpy) WithTransactionalDbSession(ctx context.Context, callback sqlstore.DBTransactionFunc) error {
	s.withTransactionalDbSessionCalled = true
	return s.DB.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		s.lastSession = sess
		return callback(sess)
	})
}

func TestIntegration_GetLibraryPanelConnections(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	scenarioWithPanel(t, "When an admin tries to get connections of library panel, it should succeed and return correct result",
		func(t *testing.T, sc scenarioContext) {
			var expected = func(res model.LibraryElementConnectionsResponse) model.LibraryElementConnectionsResponse {
				return model.LibraryElementConnectionsResponse{
					Result: []model.LibraryElementConnectionDTO{
						{
							ID:           res.Result[0].ID, // nolint:staticcheck
							Kind:         sc.initialResult.Result.Kind,
							ElementID:    1,
							ConnectionID: 1,
							Created:      res.Result[0].Created,
							CreatedBy: model.LibraryElementDTOMetaUser{
								Id:        1,
								Name:      userInDbName,
								AvatarUrl: userInDbAvatar,
							},
						},
					},
				}
			}

			sc.defaultGetDashByLP.Unset()
			sc.dashboardSvc.On("GetDashboardsByLibraryPanelUID", mock.Anything, mock.Anything, mock.Anything).Return([]*dashboards.DashboardRef{
				{
					ID:  1,
					UID: "",
				},
			}, nil)

			sc.ctx.Req = web.SetURLParams(sc.ctx.Req, map[string]string{":uid": sc.initialResult.Result.UID})
			resp := sc.service.getConnectionsHandler(sc.reqContext)
			var result = validateAndUnMarshalConnectionResponse(t, resp)

			if diff := cmp.Diff(expected(result), result, getCompareOptions()...); diff != "" {
				t.Fatalf("Result mismatch (-want +got):\n%s", diff)
			}
		})
}

type libraryElement struct {
	ID    int64 `json:"id"`
	OrgID int64 `json:"orgId"`
	// Deprecated: use FolderUID instead
	FolderID    int64                       `json:"folderId"`
	FolderUID   string                      `json:"folderUid"`
	UID         string                      `json:"uid"`
	Name        string                      `json:"name"`
	Kind        int64                       `json:"kind"`
	Type        string                      `json:"type"`
	Description string                      `json:"description"`
	Model       map[string]any              `json:"model"`
	Version     int64                       `json:"version"`
	Meta        model.LibraryElementDTOMeta `json:"meta"`
}

type libraryElementResult struct {
	Result libraryElement `json:"result"`
}

type libraryElementArrayResult struct {
	Result []libraryElement `json:"result"`
}

type libraryElementsSearch struct {
	Result libraryElementsSearchResult `json:"result"`
}

type libraryElementsSearchResult struct {
	TotalCount int64            `json:"totalCount"`
	Elements   []libraryElement `json:"elements"`
	Page       int              `json:"page"`
	PerPage    int              `json:"perPage"`
}

func getCreatePanelCommand(folderID int64, folderUID string, name string) model.CreateLibraryElementCommand {
	command := getCreateCommandWithModel(folderID, folderUID, name, model.PanelElement, []byte(`
			{
			  "datasource": "${DS_GDEV-TESTDATA}",
			  "id": 1,
			  "title": "Text - Library Panel",
			  "type": "text",
			  "description": "A description"
			}
		`))

	return command
}

func getCreateCommandWithModel(folderID int64, folderUID, name string, kind model.LibraryElementKind, byteModel []byte) model.CreateLibraryElementCommand {
	command := model.CreateLibraryElementCommand{
		FolderUID: &folderUID,
		Name:      name,
		Model:     byteModel,
		Kind:      int64(kind),
	}

	return command
}

type scenarioContext struct {
	ctx                *web.Context
	service            *LibraryElementService
	reqContext         *contextmodel.ReqContext
	user               user.SignedInUser
	folder             *folder.Folder
	initialResult      libraryElementResult
	sqlStore           db.DB
	log                log.Logger
	folderSvc          *foldertest.FakeService
	dashboardSvc       *dashboards.FakeDashboardService
	defaultGetDashByLP *mock.Call
}

func createFolder(t *testing.T, sc scenarioContext, title string, folderSvc *foldertest.FakeService) *folder.Folder {
	t.Helper()
	ctx := identity.WithRequester(t.Context(), &sc.user)
	f, err := folderSvc.Create(ctx, &folder.CreateFolderCommand{
		OrgID: sc.user.OrgID, Title: title, UID: "uid_for_" + title, SignedInUser: &sc.user,
	})
	require.NoError(t, err)
	folderSvc.ExpectedFolder = f
	folderSvc.ExpectedFolders = append(folderSvc.ExpectedFolders, f)

	// Set user permissions on the newly created folder so that they can interact with library elements stored in it
	sc.reqContext.Permissions[sc.user.OrgID][folder.ActionFoldersWrite] = append(sc.reqContext.Permissions[sc.user.OrgID][folder.ActionFoldersWrite], folder.ScopeFoldersProvider.GetResourceScopeUID(f.UID))
	sc.reqContext.Permissions[sc.user.OrgID][folder.ActionFoldersRead] = append(sc.reqContext.Permissions[sc.user.OrgID][folder.ActionFoldersRead], folder.ScopeFoldersProvider.GetResourceScopeUID(f.UID))
	sc.reqContext.Permissions[sc.user.OrgID][dashboards.ActionDashboardsCreate] = append(sc.reqContext.Permissions[sc.user.OrgID][dashboards.ActionDashboardsCreate], folder.ScopeFoldersProvider.GetResourceScopeUID(f.UID))

	return f
}

func validateAndUnMarshalResponse(t *testing.T, resp response.Response) libraryElementResult {
	t.Helper()

	require.Equal(t, 200, resp.Status())

	var result = libraryElementResult{}
	err := json.Unmarshal(resp.Body(), &result)
	require.NoError(t, err)

	return result
}

func validateAndUnMarshalConnectionResponse(t *testing.T, resp response.Response) model.LibraryElementConnectionsResponse {
	t.Helper()
	require.Equal(t, 200, resp.Status())
	var result = model.LibraryElementConnectionsResponse{}
	err := json.Unmarshal(resp.Body(), &result)
	require.NoError(t, err)
	return result
}

func validateAndUnMarshalArrayResponse(t *testing.T, resp response.Response) libraryElementArrayResult {
	t.Helper()

	require.Equal(t, 200, resp.Status())
	var result = libraryElementArrayResult{}
	err := json.Unmarshal(resp.Body(), &result)
	require.NoError(t, err)

	return result
}

// setupTestScenario performs the common setup for library element tests
func setupTestScenario(t *testing.T) scenarioContext {
	t.Helper()

	orgID := int64(1)
	role := org.RoleAdmin
	usr := user.SignedInUser{
		UserID:     1,
		Name:       "Signed In User",
		Login:      "signed_in_user",
		Email:      "signed.in.user@test.com",
		OrgID:      orgID,
		OrgRole:    role,
		LastSeenAt: time.Now(),
		IDToken:    "test-id-token",
		// Allow user to create folders and library elements
		Permissions: map[int64]map[string][]string{
			1: {
				folder.ActionFoldersCreate: {folder.ScopeFoldersAll},
				folder.ActionFoldersWrite:  {folder.ScopeFoldersAll},
				folder.ActionFoldersRead:   {folder.ScopeFoldersAll},
				ActionLibraryPanelsCreate:  {folder.ScopeFoldersAll},
				ActionLibraryPanelsRead:    {ScopeLibraryPanelsAll},
				ActionLibraryPanelsWrite:   {ScopeLibraryPanelsAll},
				ActionLibraryPanelsDelete:  {ScopeLibraryPanelsAll},
			},
		},
	}
	req := &http.Request{
		Header: http.Header{
			"Content-Type": []string{"application/json"},
		},
	}
	ctx := identity.WithRequester(t.Context(), &usr)
	req = req.WithContext(ctx)
	webCtx := web.Context{Req: req}

	features := featuremgmt.WithFeatures()
	tracer := tracing.InitializeTracerForTest()
	sqlStore, cfg := db.InitTestDBWithCfg(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	t.Cleanup(db.CleanupTestDB)
	quotaService := quotatest.New(false, nil)
	ac := acimpl.ProvideAccessControl(features)
	folderPermissions := acmock.NewMockedPermissionsService()
	folderPermissions.On("SetPermissions", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]accesscontrol.ResourcePermission{}, nil)
	publicDash := &publicdashboards.FakePublicDashboardServiceWrapper{}
	publicDash.On("DeleteByDashboardUIDs", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	folderSvc := foldertest.NewFakeService()
	f := &folder.Folder{
		ID:    1, //nolint:staticcheck // Exercise legacy field compatibility.
		OrgID: 1,
		UID:   "uid_for_ScenarioFolder",
		Title: "ScenarioFolder",
	}
	folderSvc.ExpectedFolder = f
	folderSvc.ExpectedFolders = []*folder.Folder{f}

	dashService := dashboards.NewFakeDashboardService(t)

	provenanceStore := ngprovenance.ProvideProvenanceStore(features, sqlStore)
	alertStore, err := ngrules.ProvideRuleStore(cfg, features, sqlStore, &foldertest.FakeService{}, ac, provenanceStore)
	require.NoError(t, err)
	_, err = ngrulesvc.ProvideService(alertStore, folderSvc)
	require.NoError(t, err)
	service := LibraryElementService{
		Cfg:                       cfg,
		features:                  featuremgmt.WithFeatures(),
		SQLStore:                  sqlStore,
		folderService:             folderSvc,
		dashboardsService:         dashService,
		ConnectedDashboardsFinder: dashService,
		AccessControl:             ac,
		log:                       log.NewNopLogger(),
		treeCache:                 newFolderTreeCache(folderSvc, false),
	}

	service.AccessControl.RegisterScopeAttributeResolver(LibraryPanelUIDScopeResolver(&service, folderSvc))

	// deliberate difference between signed in user and user in db to make it crystal clear
	// what to expect in the tests
	// In the real world these are identical
	cmd := user.CreateUserCommand{
		Email: "user.in.db@test.com",
		Name:  "User In DB",
		Login: userInDbName,
	}
	orgSvc, err := orgimpl.ProvideService(legacysql.NewDatabaseProvider(sqlStore), cfg, quotaService)
	require.NoError(t, err)
	usrSvc, err := userimpl.ProvideService(
		legacysql.NewDatabaseProvider(sqlStore), orgSvc, cfg, nil, nil, tracer,
		quotaService, supportbundlestest.NewFakeBundleService(), nil,
	)
	require.NoError(t, err)
	_, err = usrSvc.Create(t.Context(), &cmd)
	require.NoError(t, err)

	defaultGetDashByLP := dashService.On("GetDashboardsByLibraryPanelUID", mock.Anything, mock.Anything, mock.Anything).Maybe().Return([]*dashboards.DashboardRef{}, nil)

	sc := scenarioContext{
		user:     usr,
		ctx:      &webCtx,
		service:  &service,
		sqlStore: sqlStore,
		reqContext: &contextmodel.ReqContext{
			Context:      &webCtx,
			SignedInUser: &usr,
		},
		folderSvc:          folderSvc,
		dashboardSvc:       dashService,
		defaultGetDashByLP: defaultGetDashByLP,
	}

	sc.folder = createFolder(t, sc, "ScenarioFolder", folderSvc)

	return sc
}

func scenarioWithPanel(t *testing.T, desc string, fn func(t *testing.T, sc scenarioContext)) {
	t.Helper()

	t.Run(desc, func(t *testing.T) {
		sc := setupTestScenario(t)

		// nolint:staticcheck
		command := getCreatePanelCommand(sc.folder.ID, sc.folder.UID, "Text - Library Panel")
		sc.reqContext.Req.Body = mockRequestBody(command)
		resp := sc.service.createHandler(sc.reqContext)
		sc.initialResult = validateAndUnMarshalResponse(t, resp)
		sc.log = log.New("libraryelements-test")

		fn(t, sc)
	})
}

// testScenario is a wrapper around t.Run performing common setup for library panel tests.
// It takes your real test function as a callback.
func testScenario(t *testing.T, desc string, fn func(t *testing.T, sc scenarioContext)) {
	t.Helper()

	t.Run(desc, func(t *testing.T) {
		sc := setupTestScenario(t)

		fn(t, sc)
	})
}

func getCompareOptions() []cmp.Option {
	return []cmp.Option{
		cmp.Transformer("Time", func(in time.Time) int64 {
			return in.UTC().Unix()
		}),
	}
}

func mockRequestBody(v any) io.ReadCloser {
	b, _ := json.Marshal(v)
	return io.NopCloser(bytes.NewReader(b))
}
