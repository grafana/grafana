package navtreeimpl

import (
	"net/http"
	"sync"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	accesscontrolmock "github.com/grafana/grafana/pkg/services/accesscontrol/mock"
	"github.com/grafana/grafana/pkg/services/authn"
	"github.com/grafana/grafana/pkg/services/authn/authntest"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/licensing/licensingtest"
	"github.com/grafana/grafana/pkg/services/navtree"
	"github.com/grafana/grafana/pkg/services/notebooks"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
)

func TestGetAdminNode_ProvisioningLink(t *testing.T) {
	newService := func(provisioningEnabled bool) ServiceImpl {
		cfg := setting.NewCfg()
		cfg.ProvisioningEnabled = provisioningEnabled

		lic := licensingtest.NewFakeLicensing()
		lic.On("FeatureEnabled", mock.Anything).Return(false)

		return ServiceImpl{
			cfg:           cfg,
			accessControl: acimpl.ProvideAccessControl(featuremgmt.WithFeatures()),
			authnService:  &authntest.FakeService{ExpectedIdentity: &authn.Identity{}},
			license:       lic,
			features:      featuremgmt.WithFeatures(),
		}
	}

	newAdminReqCtx := func() *contextmodel.ReqContext {
		httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
		return &contextmodel.ReqContext{
			SignedInUser: &user.SignedInUser{OrgRole: org.RoleAdmin},
			IsSignedIn:   true,
			Context:      &web.Context{Req: httpReq},
		}
	}

	hasProvisioningLink := func(node *navtree.NavLink) bool {
		for _, section := range node.Children {
			for _, link := range section.Children {
				if link.Id == "provisioning" {
					return true
				}
			}
		}
		return false
	}

	t.Run("shows provisioning link when enabled", func(t *testing.T) {
		svc := newService(true)
		node, err := svc.getAdminNode(newAdminReqCtx())
		require.NoError(t, err)
		require.True(t, hasProvisioningLink(node))
	})

	t.Run("hides provisioning link when disabled", func(t *testing.T) {
		svc := newService(false)
		node, err := svc.getAdminNode(newAdminReqCtx())
		require.NoError(t, err)
		require.False(t, hasProvisioningLink(node))
	})
}

func TestGetAdminNode_ExtensionsLink(t *testing.T) {
	newService := func(env string) ServiceImpl {
		cfg := setting.NewCfg()
		cfg.Env = env

		lic := licensingtest.NewFakeLicensing()
		lic.On("FeatureEnabled", mock.Anything).Return(false)

		return ServiceImpl{
			cfg:           cfg,
			accessControl: acimpl.ProvideAccessControl(featuremgmt.WithFeatures()),
			authnService:  &authntest.FakeService{ExpectedIdentity: &authn.Identity{}},
			license:       lic,
			features:      featuremgmt.WithFeatures(),
		}
	}

	newReqCtx := func(permissions map[string][]string) *contextmodel.ReqContext {
		httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
		return &contextmodel.ReqContext{
			SignedInUser: &user.SignedInUser{
				OrgID:       1,
				OrgRole:     org.RoleAdmin,
				Permissions: map[int64]map[string][]string{1: permissions},
			},
			IsSignedIn: true,
			Context:    &web.Context{Req: httpReq},
		}
	}

	hasExtensionsLink := func(node *navtree.NavLink) bool {
		for _, section := range node.Children {
			for _, link := range section.Children {
				if link.Id == "extensions" {
					return true
				}
			}
		}
		return false
	}

	t.Run("hides the extensions link in dev without plugin permissions", func(t *testing.T) {
		svc := newService(setting.Dev)
		node, err := svc.getAdminNode(newReqCtx(map[string][]string{}))
		require.NoError(t, err)
		require.False(t, hasExtensionsLink(node))
	})

	t.Run("shows the extensions link in dev with plugin write access", func(t *testing.T) {
		svc := newService(setting.Dev)
		node, err := svc.getAdminNode(newReqCtx(map[string][]string{"plugins:write": {}}))
		require.NoError(t, err)
		require.True(t, hasExtensionsLink(node))
	})

	t.Run("hides the extensions link outside dev without the toggle", func(t *testing.T) {
		svc := newService(setting.Prod)
		node, err := svc.getAdminNode(newReqCtx(map[string][]string{"plugins:write": {}}))
		require.NoError(t, err)
		require.False(t, hasExtensionsLink(node))
	})
}

func TestBuildDashboardNavLinks(t *testing.T) {
	newService := func() ServiceImpl {
		return ServiceImpl{
			cfg:           setting.NewCfg(),
			accessControl: acimpl.ProvideAccessControl(featuremgmt.WithFeatures()),
			features:      featuremgmt.WithFeatures(),
		}
	}

	hasPlaylistLink := func(navLinks []*navtree.NavLink) bool {
		for _, link := range navLinks {
			if link.Id == "dashboards/playlists" {
				return true
			}
		}
		return false
	}

	t.Run("Should show Playlists link for an anonymous Viewer", func(t *testing.T) {
		httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
		reqCtx := &contextmodel.ReqContext{
			SignedInUser: &user.SignedInUser{
				IsAnonymous: true,
				OrgRole:     org.RoleViewer,
			},
			IsSignedIn: false,
			Context:    &web.Context{Req: httpReq},
		}

		service := newService()
		navLinks := service.buildDashboardNavLinks(reqCtx)

		require.True(t, hasPlaylistLink(navLinks), "expected anonymous Viewer to see the Playlists nav link")
	})

	t.Run("Should not show Playlists link for an unauthenticated user", func(t *testing.T) {
		httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
		reqCtx := &contextmodel.ReqContext{
			SignedInUser: &user.SignedInUser{
				IsAnonymous: false,
				OrgRole:     org.RoleViewer,
			},
			IsSignedIn: false,
			Context:    &web.Context{Req: httpReq},
		}

		service := newService()
		navLinks := service.buildDashboardNavLinks(reqCtx)

		require.False(t, hasPlaylistLink(navLinks), "expected unauthenticated user to not see the Playlists nav link")
	})
}

// openfeatureTestMutex serializes tests that swap the global OpenFeature provider.
var openfeatureTestMutex sync.Mutex

func setOpenFeatureFlags(t *testing.T, flags map[string]bool) {
	t.Helper()
	openfeatureTestMutex.Lock()
	// Registered before anything that can FailNow, so a failed assertion below cannot leave the
	// mutex locked and deadlock the rest of the package.
	t.Cleanup(func() {
		_ = openfeature.SetProviderAndWait(openfeature.NoopProvider{})
		openfeatureTestMutex.Unlock()
	})

	inMem := make(map[string]memprovider.InMemoryFlag, len(flags))
	for name, value := range flags {
		inMem[name] = setting.NewInMemoryFlag(name, value)
	}
	provider, err := featuremgmt.CreateStaticProviderWithStandardFlags(inMem)
	require.NoError(t, err)
	require.NoError(t, openfeature.SetProviderAndWait(provider))
}

func TestBuildNotebooksNavLink(t *testing.T) {
	newService := func(canReadNotebooks bool) *ServiceImpl {
		return &ServiceImpl{
			cfg:           setting.NewCfg(),
			accessControl: actest.FakeAccessControl{ExpectedEvaluate: canReadNotebooks},
			features:      featuremgmt.WithFeatures(),
		}
	}

	newReqCtx := func(isSignedIn bool) *contextmodel.ReqContext {
		httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
		return &contextmodel.ReqContext{
			SignedInUser: &user.SignedInUser{OrgRole: org.RoleViewer},
			IsSignedIn:   isSignedIn,
			Context:      &web.Context{Req: httpReq},
		}
	}

	t.Run("Should show Notebooks for a signed-in user with notebook read access when the flag is on", func(t *testing.T) {
		setOpenFeatureFlags(t, map[string]bool{featuremgmt.FlagDashboardNotebooks: true})

		link := newService(true).buildNotebooksNavLink(newReqCtx(true))

		require.NotNil(t, link)
		require.Equal(t, navtree.NavIDNotebooks, link.Id)
		require.Equal(t, "/notebooks", link.Url)
	})

	t.Run("Should not show Notebooks when the flag is off", func(t *testing.T) {
		setOpenFeatureFlags(t, map[string]bool{featuremgmt.FlagDashboardNotebooks: false})

		require.Nil(t, newService(true).buildNotebooksNavLink(newReqCtx(true)))
	})

	t.Run("Should not show Notebooks without notebook read access", func(t *testing.T) {
		setOpenFeatureFlags(t, map[string]bool{featuremgmt.FlagDashboardNotebooks: true})

		require.Nil(t, newService(false).buildNotebooksNavLink(newReqCtx(true)))
	})

	t.Run("Should not show Notebooks for an unauthenticated user", func(t *testing.T) {
		setOpenFeatureFlags(t, map[string]bool{featuremgmt.FlagDashboardNotebooks: true})

		require.Nil(t, newService(true).buildNotebooksNavLink(newReqCtx(false)))
	})

	folderEditor := []ac.Permission{
		{Action: notebooks.ActionNotebooksRead, Scope: "folders:uid:team"},
		{Action: notebooks.ActionNotebooksCreate, Scope: "folders:uid:team"},
	}
	for _, testCase := range []struct {
		name            string
		permissions     []ac.Permission
		folders, picker bool
		wantSection     bool
		wantCreate      bool
	}{
		{
			name:        "General reader keeps the section throughout the migration",
			permissions: []ac.Permission{{Action: notebooks.ActionNotebooksRead, Scope: "folders:uid:general"}},
			wantSection: true,
		},
		{
			name:        "a picker cannot enable folder storage",
			permissions: folderEditor, picker: true,
		},
		{
			name:        "a folder editor can see existing notebooks before the picker ships",
			permissions: folderEditor, folders: true, wantSection: true,
		},
		{
			name:        "a folder editor can choose a target once the picker ships",
			permissions: folderEditor, folders: true, picker: true, wantSection: true, wantCreate: true,
		},
		{
			name:        "a named folder alone does not expose folderless notebooks",
			permissions: []ac.Permission{{Action: notebooks.ActionNotebooksRead, Scope: "folders:uid:team"}},
		},
		{
			name: "a direct notebook grant still shows the section alongside a folder grant",
			permissions: []ac.Permission{
				{Action: notebooks.ActionNotebooksRead, Scope: "folders:uid:team"},
				{Action: notebooks.ActionNotebooksRead, Scope: "notebooks:uid:one"},
			},
			wantSection: true,
		},
		{
			name: "a reader with edit rights only in a named folder cannot create at root",
			permissions: []ac.Permission{
				{Action: notebooks.ActionNotebooksRead, Scope: "notebooks:*"},
				{Action: notebooks.ActionNotebooksCreate, Scope: "folders:uid:team"},
			},
			wantSection: true,
		},
		{
			name: "wildcard read and creation in General show both actions",
			permissions: []ac.Permission{
				{Action: notebooks.ActionNotebooksRead, Scope: "folders:uid:*"},
				{Action: notebooks.ActionNotebooksCreate, Scope: "folders:uid:general"},
			},
			wantSection: true,
			wantCreate:  true,
		},
		{
			name:        "reader has no create action",
			permissions: []ac.Permission{{Action: notebooks.ActionNotebooksRead}},
			wantSection: true,
		},
		{
			name:        "creator has a create action",
			permissions: []ac.Permission{{Action: notebooks.ActionNotebooksRead}, {Action: notebooks.ActionNotebooksCreate}},
			wantSection: true,
			wantCreate:  true,
		},
		{
			name:        "create permission alone does not expose the section",
			permissions: []ac.Permission{{Action: notebooks.ActionNotebooksCreate}},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			setOpenFeatureFlags(t, map[string]bool{
				featuremgmt.FlagDashboardNotebooks:       true,
				featuremgmt.FlagDashboardNotebookFolders: testCase.picker,
			})
			saved := notebooks.FolderSupport
			notebooks.FolderSupport = &testCase.folders
			t.Cleanup(func() { notebooks.FolderSupport = saved })
			cfg := setting.NewCfg()
			cfg.AppSubURL = "/grafana"
			service := &ServiceImpl{
				cfg:           cfg,
				accessControl: accesscontrolmock.New().WithPermissions(testCase.permissions),
				features:      featuremgmt.WithFeatures(),
			}
			req := newReqCtx(true)
			req.OrgID = 1
			req.Permissions = map[int64]map[string][]string{1: ac.GroupScopesByActionContext(t.Context(), testCase.permissions)}
			link := service.buildNotebooksNavLink(req)
			if !testCase.wantSection {
				require.Nil(t, link)
				return
			}
			require.NotNil(t, link)
			require.Equal(t, "/grafana/notebooks", link.Url)
			if !testCase.wantCreate {
				require.Empty(t, link.Children)
				return
			}
			require.Equal(t, []*navtree.NavLink{{
				Text: "New notebook", Id: "notebooks/new", Icon: "plus",
				Url: "/grafana/notebooks/new?edit=true", HideFromTabs: true, IsCreateAction: true,
			}}, link.Children)
		})
	}
}

func TestBuildStarredNavLink(t *testing.T) {
	newService := func() *ServiceImpl {
		cfg := setting.NewCfg()
		cfg.AppSubURL = "/grafana"
		return &ServiceImpl{cfg: cfg}
	}

	newReqCtx := func(isSignedIn bool) *contextmodel.ReqContext {
		httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
		return &contextmodel.ReqContext{
			IsSignedIn: isSignedIn,
			Context:    &web.Context{Req: httpReq},
		}
	}

	t.Run("Should show Starred for a signed-in user without dashboard read access", func(t *testing.T) {
		link := newService().buildStarredNavLink(newReqCtx(true))

		require.NotNil(t, link)
		require.Equal(t, "starred", link.Id)
		require.Equal(t, "/grafana/dashboards?starred", link.Url)
		require.Equal(t, "starred-empty", link.EmptyMessageId)
	})

	t.Run("Should not show Starred for an anonymous user", func(t *testing.T) {
		require.Nil(t, newService().buildStarredNavLink(newReqCtx(false)))
	})
}

func TestBuildAlertNavLinks(t *testing.T) {
	ruleReadPermission := []ac.Permission{{Action: ac.ActionAlertingRuleRead, Scope: "*"}}

	testCases := []struct {
		name            string
		stateHistory    setting.UnifiedAlertingStateHistorySettings
		permissions     []ac.Permission
		expectedVisible bool
	}{
		{
			name:            "annotations backend cannot serve the history page",
			stateHistory:    setting.UnifiedAlertingStateHistorySettings{Enabled: true, Backend: "annotations"},
			permissions:     ruleReadPermission,
			expectedVisible: false,
		},
		{
			name:            "loki backend serves the history page",
			stateHistory:    setting.UnifiedAlertingStateHistorySettings{Enabled: true, Backend: "loki"},
			permissions:     ruleReadPermission,
			expectedVisible: true,
		},
		{
			name:            "multiple backend with loki as primary serves the history page",
			stateHistory:    setting.UnifiedAlertingStateHistorySettings{Enabled: true, Backend: "multiple", MultiPrimary: "loki"},
			permissions:     ruleReadPermission,
			expectedVisible: true,
		},
		{
			name:            "multiple backend with annotations as primary cannot serve the history page",
			stateHistory:    setting.UnifiedAlertingStateHistorySettings{Enabled: true, Backend: "multiple", MultiPrimary: "annotations"},
			permissions:     ruleReadPermission,
			expectedVisible: false,
		},
		{
			name:            "disabled state history has nothing to show",
			stateHistory:    setting.UnifiedAlertingStateHistorySettings{Enabled: false, Backend: "loki"},
			permissions:     ruleReadPermission,
			expectedVisible: false,
		},
		{
			name:            "user without rule read permission does not see the history page",
			stateHistory:    setting.UnifiedAlertingStateHistorySettings{Enabled: true, Backend: "loki"},
			permissions:     nil,
			expectedVisible: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.UnifiedAlerting.StateHistory = tc.stateHistory

			service := ServiceImpl{
				cfg:           cfg,
				accessControl: accesscontrolmock.New().WithPermissions(tc.permissions),
				features:      featuremgmt.WithFeatures(),
			}

			httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
			reqCtx := &contextmodel.ReqContext{
				SignedInUser: &user.SignedInUser{OrgRole: org.RoleViewer},
				IsSignedIn:   true,
				Context:      &web.Context{Req: httpReq},
			}

			alertNav := service.buildAlertNavLinks(reqCtx)

			require.Equal(t, tc.expectedVisible, hasHistoryLink(alertNav), "unexpected visibility of the alert history nav link")
		})
	}
}

func hasHistoryLink(alertNav *navtree.NavLink) bool {
	return findChildLink(alertNav, "alerts-history") != nil
}

func TestBuildAlertNavLinks_AlertActivity(t *testing.T) {
	prometheusStateHistory := setting.UnifiedAlertingStateHistorySettings{Enabled: true, Backend: "prometheus", PrometheusTargetDatasourceUID: "prom-uid"}
	permissions := []ac.Permission{
		{Action: ac.ActionAlertingRuleRead, Scope: "*"},
		{Action: ac.ActionAlertingInstanceRead, Scope: "*"},
	}

	testCases := []struct {
		name               string
		stateHistory       setting.UnifiedAlertingStateHistorySettings
		features           []any
		expectedActivityID string
		expectedGroups     bool
	}{
		{
			name:               "shown when state history writes to prometheus",
			stateHistory:       prometheusStateHistory,
			features:           []any{featuremgmt.FlagAlertingTriage},
			expectedActivityID: "alert-activity",
			expectedGroups:     false,
		},
		{
			// Grafana Cloud: a separate ruler service writes the metrics, this Grafana only writes to Loki
			name:               "shown when a target data source is set with the loki backend",
			stateHistory:       setting.UnifiedAlertingStateHistorySettings{Enabled: true, Backend: "loki", PrometheusTargetDatasourceUID: "prom-uid"},
			features:           []any{featuremgmt.FlagAlertingTriage},
			expectedActivityID: "alert-activity",
			expectedGroups:     false,
		},
		{
			name:               "hidden when no target data source is set",
			stateHistory:       setting.UnifiedAlertingStateHistorySettings{Enabled: true, Backend: "loki"},
			features:           []any{featuremgmt.FlagAlertingTriage},
			expectedActivityID: "",
			expectedGroups:     true,
		},
		{
			name:               "hidden when the feature flag is turned off",
			stateHistory:       prometheusStateHistory,
			features:           nil,
			expectedActivityID: "",
			expectedGroups:     true,
		},
		{
			name:               "keeps alert groups when alert activity is unavailable",
			stateHistory:       setting.UnifiedAlertingStateHistorySettings{Enabled: true, Backend: "annotations"},
			features:           []any{featuremgmt.FlagAlertingTriage},
			expectedActivityID: "",
			expectedGroups:     true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.UnifiedAlerting.StateHistory = tc.stateHistory

			service := ServiceImpl{
				cfg:           cfg,
				accessControl: accesscontrolmock.New().WithPermissions(permissions),
				features:      featuremgmt.WithFeatures(tc.features...),
			}

			httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
			reqCtx := &contextmodel.ReqContext{
				SignedInUser: &user.SignedInUser{OrgRole: org.RoleViewer},
				IsSignedIn:   true,
				Context:      &web.Context{Req: httpReq},
			}

			alertNav := service.buildAlertNavLinks(reqCtx)

			require.Equal(t, tc.expectedActivityID != "", findChildLink(alertNav, "alert-activity") != nil, "unexpected visibility of the alert activity nav link")
			require.Equal(t, tc.expectedGroups, findChildLink(alertNav, "groups") != nil, "unexpected visibility of the alert groups nav link")
		})
	}
}

func findChildLink(nav *navtree.NavLink, id string) *navtree.NavLink {
	if nav == nil {
		return nil
	}
	for _, link := range nav.Children {
		if link.Id == id {
			return link
		}
	}
	return nil
}

func TestBuildAlertNavLinks_GmaOnlyListView(t *testing.T) {
	ruleReadPermission := []ac.Permission{{Action: ac.ActionAlertingRuleRead, Scope: "*"}}

	newReqCtx := func(role org.RoleType) *contextmodel.ReqContext {
		httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
		return &contextmodel.ReqContext{
			SignedInUser: &user.SignedInUser{OrgRole: role},
			IsSignedIn:   true,
			Context:      &web.Context{Req: httpReq},
		}
	}

	t.Run("flag off keeps the combined Alert rules entry", func(t *testing.T) {
		setOpenFeatureFlags(t, map[string]bool{featuremgmt.FlagAlertingGmaOnlyListView: false})

		service := ServiceImpl{
			cfg:           setting.NewCfg(),
			accessControl: accesscontrolmock.New().WithPermissions(ruleReadPermission),
			features:      featuremgmt.WithFeatures(),
		}

		alertNav := service.buildAlertNavLinks(newReqCtx(org.RoleAdmin))

		require.Equal(t, "/alerting/list", findChildLink(alertNav, "alert-rules").Url, "expected the combined Alert rules entry")
		require.Nil(t, findChildLink(alertNav, "recording-rules"))
	})

	t.Run("flag on replaces Alert rules with peer Alert/Recording entries", func(t *testing.T) {
		setOpenFeatureFlags(t, map[string]bool{featuremgmt.FlagAlertingGmaOnlyListView: true})

		service := ServiceImpl{
			cfg:           setting.NewCfg(),
			accessControl: accesscontrolmock.New().WithPermissions(ruleReadPermission),
			features:      featuremgmt.WithFeatures(featuremgmt.FlagAlertRuleRestore, featuremgmt.FlagAlertingRuleRecoverDeleted),
		}

		alertNav := service.buildAlertNavLinks(newReqCtx(org.RoleAdmin))

		alertRulesLink := findChildLink(alertNav, "alert-rules")
		require.NotNil(t, alertRulesLink, "expected a peer Alert rules entry")
		require.Equal(t, "/alerting/rules/alert", alertRulesLink.Url)

		recordingRulesLink := findChildLink(alertNav, "recording-rules")
		require.NotNil(t, recordingRulesLink, "expected a peer Recording rules entry")
		require.Equal(t, "/alerting/rules/recording", recordingRulesLink.Url)
	})

	t.Run("flag on with only data source-managed read permission shows neither entry", func(t *testing.T) {
		setOpenFeatureFlags(t, map[string]bool{featuremgmt.FlagAlertingGmaOnlyListView: true})

		service := ServiceImpl{
			cfg:           setting.NewCfg(),
			accessControl: accesscontrolmock.New().WithPermissions([]ac.Permission{{Action: ac.ActionAlertingRuleExternalRead, Scope: "*"}}),
			features:      featuremgmt.WithFeatures(),
		}

		alertNav := service.buildAlertNavLinks(newReqCtx(org.RoleViewer))

		require.Nil(t, findChildLink(alertNav, "alert-rules"))
		require.Nil(t, findChildLink(alertNav, "recording-rules"))
	})

	t.Run("flag on without Grafana-managed read permission shows neither entry", func(t *testing.T) {
		setOpenFeatureFlags(t, map[string]bool{featuremgmt.FlagAlertingGmaOnlyListView: true})

		service := ServiceImpl{
			cfg:           setting.NewCfg(),
			accessControl: accesscontrolmock.New().WithPermissions(nil),
			features:      featuremgmt.WithFeatures(),
		}

		alertNav := service.buildAlertNavLinks(newReqCtx(org.RoleViewer))

		require.Nil(t, findChildLink(alertNav, "alert-rules"))
		require.Nil(t, findChildLink(alertNav, "recording-rules"))
	})
}
