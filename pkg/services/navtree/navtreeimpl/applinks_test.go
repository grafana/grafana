package navtreeimpl

import (
	"encoding/json"
	"net/http"
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/plugins"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	accesscontrolmock "github.com/grafana/grafana/pkg/services/accesscontrol/mock"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/navtree"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginaccesscontrol"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/require"
)

func TestAddAppLinks(t *testing.T) {
	httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
	reqCtx := &contextmodel.ReqContext{SignedInUser: &user.SignedInUser{}, Context: &web.Context{Req: httpReq}}
	permissions := []ac.Permission{
		{Action: pluginaccesscontrol.ActionAppAccess, Scope: "*"},
		{Action: pluginaccesscontrol.ActionInstall, Scope: "*"},
		{Action: datasources.ActionCreate, Scope: "*"},
		{Action: datasources.ActionRead, Scope: "*"},
	}

	testApp1 := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:   "test-app1",
			Name: "Test app1 name",
			Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{
					Name:       "Catalog",
					Path:       "/a/test-app1/catalog",
					Type:       "page",
					AddToNav:   true,
					DefaultNav: true,
				},
				{
					Name:     "Page2",
					Path:     "/a/test-app1/page2",
					Type:     "page",
					AddToNav: true,
				},
			},
		},
	}

	testApp2 := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:   "test-app2",
			Name: "Test app2 name",
			Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{
					Name:       "Hello",
					Path:       "/a/quick-app/catalog",
					Type:       "page",
					AddToNav:   true,
					DefaultNav: true,
				},
			},
		},
	}

	testApp3 := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:   "test-app3",
			Name: "Test app3 name",
			Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{
					Name:       "Default page",
					Path:       "/a/test-app3/default",
					Type:       "page",
					AddToNav:   true,
					DefaultNav: true,
				},
				{
					Name:     "Random page",
					Path:     "/a/test-app3/random-page",
					Type:     "page",
					AddToNav: true,
				},
				{
					Name:     "Add new connection",
					Path:     "/connections/add-new-connection",
					Type:     "page",
					AddToNav: false,
				},
			},
		},
	}

	pluginSettings := pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
		testApp1.ID: {ID: 0, OrgID: 1, PluginID: testApp1.ID, PluginVersion: "1.0.0", Enabled: true},
		testApp2.ID: {ID: 0, OrgID: 1, PluginID: testApp2.ID, PluginVersion: "1.0.0", Enabled: true},
		testApp3.ID: {ID: 0, OrgID: 1, PluginID: testApp3.ID, PluginVersion: "1.0.0", Enabled: true},
	}}

	service := ServiceImpl{
		log:            log.New("navtree"),
		cfg:            setting.NewCfg(),
		accessControl:  accesscontrolmock.New().WithPermissions(permissions),
		pluginSettings: &pluginSettings,
		features:       featuremgmt.WithFeatures(),
		pluginStore: &pluginstore.FakePluginStore{
			PluginList: []pluginstore.Plugin{testApp1, testApp2, testApp3},
		},
	}

	t.Run("Should move apps to 'More apps' category", func(t *testing.T) {
		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)

		appsNode := treeRoot.FindById(navtree.NavIDApps)
		require.NotNil(t, appsNode)
		require.Equal(t, "More apps", appsNode.Text)
		require.Len(t, appsNode.Children, 3)
		require.Equal(t, testApp1.Name, appsNode.Children[0].Text)
	})

	t.Run("Should add enabled apps with pages", func(t *testing.T) {
		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		appsNode := treeRoot.FindById(navtree.NavIDApps)
		require.Equal(t, "Test app1 name", appsNode.Children[0].Text)
		require.Equal(t, "/a/test-app1/catalog", appsNode.Children[0].Url)
		require.Equal(t, "/a/test-app1/page2", appsNode.Children[0].Children[0].Url)
	})

	t.Run("Should remove the default nav child (DefaultNav=true) and should set its URL to the plugin nav root", func(t *testing.T) {
		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)

		app1Node := treeRoot.FindById("plugin-page-test-app1")
		require.Len(t, app1Node.Children, 1) // The page include with DefaultNav=true gets removed
		require.Equal(t, "/a/test-app1/catalog", app1Node.Url)
		require.Equal(t, "Page2", app1Node.Children[0].Text)
	})

	// This can be done by using `[navigation.app_sections]` in the INI config
	t.Run("Should move apps that have root nav id configured to the root", func(t *testing.T) {
		service.navigationAppConfig = map[string]NavigationAppConfig{
			"test-app1": {SectionID: navtree.NavIDRoot},
		}

		treeRoot := navtree.NavTreeRoot{}

		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)

		// Check if the plugin gets moved to the root
		require.Len(t, treeRoot.Children, 2)
		require.Equal(t, "plugin-page-test-app1", treeRoot.Children[0].Id)

		// Check if it is not under the "More apps" section anymore
		appsNode := treeRoot.FindById(navtree.NavIDApps)
		require.NotNil(t, appsNode)
		require.Len(t, appsNode.Children, 2)
		require.Equal(t, "plugin-page-test-app2", appsNode.Children[0].Id)
		require.Equal(t, "plugin-page-test-app3", appsNode.Children[1].Id)
	})

	// This can be done by using `[navigation.app_sections]` in the INI config
	t.Run("Should move apps that have specific nav id configured to correct section", func(t *testing.T) {
		service.navigationAppConfig = map[string]NavigationAppConfig{
			"test-app1": {SectionID: navtree.NavIDCfg},
		}

		treeRoot := navtree.NavTreeRoot{}
		treeRoot.AddSection(&navtree.NavLink{
			Id: navtree.NavIDCfg,
		})

		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)

		// Check if the plugin gets moved over to the "Admin" section
		adminNode := treeRoot.FindById(navtree.NavIDCfg)
		require.NotNil(t, adminNode)
		require.Len(t, adminNode.Children, 1)
		require.Equal(t, "plugin-page-test-app1", adminNode.Children[0].Id)

		// Check if it is not under the "More apps" section anymore
		appsNode := treeRoot.FindById(navtree.NavIDApps)
		require.NotNil(t, appsNode)
		require.Len(t, appsNode.Children, 2)
		require.Equal(t, "plugin-page-test-app2", appsNode.Children[0].Id)
		require.Equal(t, "plugin-page-test-app3", appsNode.Children[1].Id)
	})

	t.Run("Should only add an 'Observability' section if a plugin exists that wants to live there", func(t *testing.T) {
		service.navigationAppConfig = map[string]NavigationAppConfig{}

		// Check if the Observability section is not there if no apps try to register to it
		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		monitoringNode := treeRoot.FindById(navtree.NavIDObservability)
		require.Nil(t, monitoringNode)

		// It should appear and once an app tries to register to it
		treeRoot = navtree.NavTreeRoot{}
		service.navigationAppConfig = map[string]NavigationAppConfig{
			"test-app1": {SectionID: navtree.NavIDObservability},
		}
		err = service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		monitoringNode = treeRoot.FindById(navtree.NavIDObservability)
		require.NotNil(t, monitoringNode)
		require.Len(t, monitoringNode.Children, 1)
		require.Equal(t, "Test app1 name", monitoringNode.Children[0].Text)
	})

	t.Run("Should add a 'Alerts and Incidents' section if a plugin exists that wants to live there", func(t *testing.T) {
		service.navigationAppConfig = map[string]NavigationAppConfig{}

		// Check if the 'Alerts and Incidents' section is not there if no apps try to register to it
		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		alertsAndIncidentsNode := treeRoot.FindById(navtree.NavIDAlertsAndIncidents)
		require.Nil(t, alertsAndIncidentsNode)

		// It should appear and once an app tries to register to it and the `Alerting` nav node is present
		treeRoot = navtree.NavTreeRoot{}
		treeRoot.AddSection(&navtree.NavLink{Id: navtree.NavIDAlerting, Text: "Alerting"})
		service.navigationAppConfig = map[string]NavigationAppConfig{
			"test-app1": {SectionID: navtree.NavIDAlertsAndIncidents},
		}
		err = service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		alertsAndIncidentsNode = treeRoot.FindById(navtree.NavIDAlertsAndIncidents)
		require.NotNil(t, alertsAndIncidentsNode)
		require.Len(t, alertsAndIncidentsNode.Children, 2)
		require.Equal(t, "Alerting", alertsAndIncidentsNode.Children[0].Text)
		require.Equal(t, "Test app1 name", alertsAndIncidentsNode.Children[1].Text)
	})

	t.Run("Should add a 'Alerts and Incidents' section if a plugin exists that wants to live there even without an alerting node", func(t *testing.T) {
		service.navigationAppConfig = map[string]NavigationAppConfig{}

		// Check if the 'Alerts and Incidents' section is not there if no apps try to register to it
		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		alertsAndIncidentsNode := treeRoot.FindById(navtree.NavIDAlertsAndIncidents)
		require.Nil(t, alertsAndIncidentsNode)

		// If there is no 'Alerting' node in the navigation then we still auto-create the 'Alerts and Incidents' section when a plugin wants to live there
		treeRoot = navtree.NavTreeRoot{}
		service.navigationAppConfig = map[string]NavigationAppConfig{
			"test-app1": {SectionID: navtree.NavIDAlertsAndIncidents},
		}
		err = service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		alertsAndIncidentsNode = treeRoot.FindById(navtree.NavIDAlertsAndIncidents)
		require.NotNil(t, alertsAndIncidentsNode)
		require.Len(t, alertsAndIncidentsNode.Children, 1)
		require.Equal(t, "Test app1 name", alertsAndIncidentsNode.Children[0].Text)
	})

	t.Run("Should use plugin name when Text is not provided in nav config, and custom Text when provided", func(t *testing.T) {
		service.navigationAppConfig = map[string]NavigationAppConfig{
			"test-app1": {SectionID: navtree.NavIDObservability, SortWeight: 1},                       // No Text - should use plugin.Name
			"test-app2": {SectionID: navtree.NavIDObservability, SortWeight: 2, Text: "Custom Label"}, // Text provided
		}

		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		treeRoot.Sort()
		monitoringNode := treeRoot.FindById(navtree.NavIDObservability)
		require.NotNil(t, monitoringNode)
		require.Len(t, monitoringNode.Children, 2)
		// test-app1 has no Text in config → uses plugin.Name
		require.Equal(t, "Test app1 name", monitoringNode.Children[0].Text)
		// test-app2 has Text in config → uses custom Text
		require.Equal(t, "Custom Label", monitoringNode.Children[1].Text)
	})

	t.Run("Should be able to control app sort order with SortWeight (smaller SortWeight displayed first)", func(t *testing.T) {
		service.navigationAppConfig = map[string]NavigationAppConfig{
			"test-app2": {SectionID: navtree.NavIDObservability, SortWeight: 2},
			"test-app1": {SectionID: navtree.NavIDObservability, SortWeight: 3},
			"test-app3": {SectionID: navtree.NavIDObservability, SortWeight: 1},
		}

		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		treeRoot.Sort()
		monitoringNode := treeRoot.FindById(navtree.NavIDObservability)

		require.NoError(t, err)
		require.Equal(t, "Test app3 name", monitoringNode.Children[0].Text)
		require.Equal(t, "Test app2 name", monitoringNode.Children[1].Text)
		require.Equal(t, "Test app1 name", monitoringNode.Children[2].Text)
	})

	t.Run("Should replace page from plugin", func(t *testing.T) {
		service.navigationAppConfig = map[string]NavigationAppConfig{}
		service.navigationAppPathConfig = map[string]NavigationAppConfig{
			"/connections/add-new-connection": {SectionID: "connections"},
		}

		// Build nav-tree and check if the "Connections" page is there
		treeRoot := navtree.NavTreeRoot{}
		treeRoot.AddSection(service.buildDataConnectionsNavLink(reqCtx))
		connectionsNode := treeRoot.FindById("connections")
		require.NotNil(t, connectionsNode)
		require.Equal(t, "Connections", connectionsNode.Text)

		// Check if the original "Add new connection" page (served by core) is there until we add the standalone plugin page
		connectDataNode := connectionsNode.Children[0]
		require.Equal(t, "Add new connection", connectDataNode.Text)
		require.Equal(t, "connections-add-new-connection", connectDataNode.Id)
		require.Equal(t, "", connectDataNode.PluginID)

		// Check if the standalone plugin page appears under the section where we registered it and if it overrides the original page
		err := service.addAppLinks(&treeRoot, reqCtx)

		require.NoError(t, err)
		require.Equal(t, "Connections", connectionsNode.Text)
		require.Equal(t, "Add new connection", connectDataNode.Text)
		require.Equal(t, "standalone-plugin-page-/connections/add-new-connection", connectDataNode.Id) // Overridden "Add new connection" page
		require.Equal(t, "test-app3", connectDataNode.PluginID)

		// Check if the standalone plugin page does not appear under the app section anymore
		// (Also checking if the Default Page got removed)
		app3Node := treeRoot.FindById("plugin-page-test-app3")
		require.NotNil(t, app3Node)
		require.Len(t, app3Node.Children, 1)
		require.Equal(t, "Random page", app3Node.Children[0].Text)

		// The plugin item should take the URL of the Default Nav
		require.Equal(t, "/a/test-app3/default", app3Node.Url)
	})

	t.Run("Should not register pages under the app plugin section unless AddToNav=true", func(t *testing.T) {
		service.navigationAppPathConfig = map[string]NavigationAppConfig{} // We don't configure it as a standalone plugin page

		treeRoot := navtree.NavTreeRoot{}
		treeRoot.AddSection(service.buildDataConnectionsNavLink(reqCtx))
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)

		// The original core page should exist under the section
		connectDataNode := treeRoot.FindById("connections-add-new-connection")
		require.Equal(t, "connections-add-new-connection", connectDataNode.Id)
		require.Equal(t, "", connectDataNode.PluginID)

		// The standalone plugin page should not be found in the navtree at all (as we didn't configure it)
		standaloneConnectDataNode := treeRoot.FindById("standalone-plugin-page-/connections/add-new-connection")
		require.Nil(t, standaloneConnectDataNode)

		// Only the pages that have `AddToNav=true` appear under the plugin navigation
		app3Node := treeRoot.FindById("plugin-page-test-app3")
		require.NotNil(t, app3Node)
		require.Len(t, app3Node.Children, 1) // It should only have a single child now
		require.Equal(t, "Random page", app3Node.Children[0].Text)
	})
}

func TestAssistantStubNav(t *testing.T) {
	httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
	reqCtx := &contextmodel.ReqContext{SignedInUser: &user.SignedInUser{}, Context: &web.Context{Req: httpReq}}
	onboardingPlugin := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:          assistantOnboardingAppID,
			Name:        "Grafana Assistant Onboarding",
			Type:        plugins.TypeApp,
			AutoEnabled: true,
		},
	}
	assistantPlugin := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:          assistantAppID,
			Name:        "Grafana Assistant",
			Type:        plugins.TypeApp,
			AutoEnabled: true,
		},
	}
	appAccess := ac.Permission{Action: pluginaccesscontrol.ActionAppAccess, Scope: "*"}
	installAccess := ac.Permission{Action: pluginaccesscontrol.ActionInstall, Scope: "*"}

	tests := []struct {
		name        string
		plugins     []pluginstore.Plugin
		permissions []ac.Permission
		wantStub    bool
	}{
		{
			name:        "adds stub when onboarding plugin is enabled and Assistant is absent",
			plugins:     []pluginstore.Plugin{onboardingPlugin},
			permissions: []ac.Permission{appAccess, installAccess},
			wantStub:    true,
		},
		{
			name:        "suppresses stub when Assistant is enabled",
			plugins:     []pluginstore.Plugin{onboardingPlugin, assistantPlugin},
			permissions: []ac.Permission{appAccess, installAccess},
		},
		{
			name:        "suppresses stub when onboarding plugin is absent",
			permissions: []ac.Permission{appAccess, installAccess},
		},
		{
			name:        "adds stub when user cannot install plugins",
			plugins:     []pluginstore.Plugin{onboardingPlugin},
			permissions: []ac.Permission{appAccess},
			wantStub:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := ServiceImpl{
				log:            log.New("navtree"),
				cfg:            setting.NewCfg(),
				accessControl:  accesscontrolmock.New().WithPermissions(tt.permissions),
				pluginSettings: &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{}},
				features:       featuremgmt.WithFeatures(),
				pluginStore:    &pluginstore.FakePluginStore{PluginList: tt.plugins},
			}

			treeRoot := navtree.NavTreeRoot{}
			err := service.addAppLinks(&treeRoot, reqCtx)
			require.NoError(t, err)

			node := treeRoot.FindById("plugin-page-" + assistantAppID)
			if !tt.wantStub {
				require.Nil(t, node)
				return
			}

			require.NotNil(t, node)
			require.Equal(t, "Assistant", node.Text)
			require.Equal(t, "/a/"+assistantAppID, node.Url)
			require.Equal(t, "ai-sparkle", node.Icon)
			require.Equal(t, assistantAppID, node.PluginID)
			require.Equal(t, int64(navtree.WeightAssistant), node.SortWeight)
		})
	}
}

func TestAddAppLinksObservabilityAssertsOrdering(t *testing.T) {
	httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
	reqCtx := &contextmodel.ReqContext{SignedInUser: &user.SignedInUser{}, Context: &web.Context{Req: httpReq}}
	permissions := []ac.Permission{
		{Action: pluginaccesscontrol.ActionAppAccess, Scope: "*"},
	}

	assertsApp := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:   "grafana-asserts-app",
			Name: "Knowledge graph",
			Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{
					Name:       "Knowledge graph",
					Path:       "/a/grafana-asserts-app/",
					Type:       "page",
					AddToNav:   true,
					DefaultNav: true,
				},
				{
					Name:     "Entity graph",
					Path:     "/a/grafana-asserts-app/entities",
					Type:     "page",
					AddToNav: true,
				},
				{
					Name:     "Application",
					Path:     "/a/grafana-asserts-app/services",
					Type:     "page",
					AddToNav: true,
				},
			},
		},
	}

	frontendApp := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:   "grafana-kowalski-app",
			Name: "Frontend",
			Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{
					Name:       "Frontend",
					Path:       "/a/grafana-kowalski-app/",
					Type:       "page",
					AddToNav:   true,
					DefaultNav: true,
				},
				{
					Name:     "Overview",
					Path:     "/a/grafana-kowalski-app/overview",
					Type:     "page",
					AddToNav: true,
				},
			},
		},
	}

	applicationApp := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:   "grafana-app-observability-app",
			Name: "Application",
			Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{
					Name:       "Application",
					Path:       "/a/grafana-app-observability-app/",
					Type:       "page",
					AddToNav:   true,
					DefaultNav: true,
				},
				{
					Name:     "Services",
					Path:     "/a/grafana-app-observability-app/services",
					Type:     "page",
					AddToNav: true,
				},
			},
		},
	}

	// Enabled and accessible, but none of its includes are added to the nav, so
	// processAppPlugin adds no node. This still lands in
	// enabledAccessibleAppPluginMap yet never adds an "Application" entry, so the
	// asserts page must stay visible (exercises the tree lookup over the map).
	applicationAppNoNav := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:   "grafana-app-observability-app",
			Name: "Application",
			Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{
					Name:     "Application",
					Path:     "/a/grafana-app-observability-app/",
					Type:     "page",
					AddToNav: false,
				},
			},
		},
	}

	agentApp := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:   "grafana-agento11y-app",
			Name: "Agent",
			Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{
					Name:       "Agent",
					Path:       "/a/grafana-agento11y-app",
					Type:       "page",
					AddToNav:   true,
					DefaultNav: true,
				},
				{
					Name:     "Fleet",
					Path:     "/a/grafana-agento11y-app/fleet",
					Type:     "page",
					AddToNav: true,
				},
				{
					Name:     "Coding agents",
					Path:     "/a/grafana-agento11y-app/coding-agents",
					Type:     "page",
					AddToNav: true,
				},
			},
		},
	}

	newService := func(pluginList []pluginstore.Plugin) ServiceImpl {
		settings := map[string]*pluginsettings.DTO{}
		for _, p := range pluginList {
			settings[p.ID] = &pluginsettings.DTO{ID: 0, OrgID: 1, PluginID: p.ID, PluginVersion: "1.0.0", Enabled: true}
		}
		service := ServiceImpl{
			log:            log.New("navtree"),
			cfg:            setting.NewCfg(),
			accessControl:  accesscontrolmock.New().WithPermissions(permissions),
			pluginSettings: &pluginsettings.FakePluginSettings{Plugins: settings},
			features:       featuremgmt.WithFeatures(),
			pluginStore:    &pluginstore.FakePluginStore{PluginList: pluginList},
		}
		// Use the production nav defaults instead of a hand-rolled map so the test
		// exercises the real section/weight config (asserts=3, Frontend=4, Application=5).
		service.readNavigationSettings()
		return service
	}

	// The Observability section only exists once an app targeting it is processed,
	// and the agent app sorts first by plugin id — so its own relocated page has to
	// be placed after addPluginToSection, or the section is not there to receive it.
	t.Run("the agent app's coding agents page sits beside Agent, even when it is the only Observability app", func(t *testing.T) {
		service := newService([]pluginstore.Plugin{agentApp})

		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		treeRoot.Sort()

		monitoringNode := treeRoot.FindById(navtree.NavIDObservability)
		require.NotNil(t, monitoringNode)
		require.Len(t, monitoringNode.Children, 2)

		require.Equal(t, "Agent", monitoringNode.Children[0].Text)
		require.Equal(t, "Coding agent", monitoringNode.Children[1].Text)
		require.Equal(t, "standalone-plugin-page-/a/grafana-agento11y-app/coding-agents", monitoringNode.Children[1].Id)
		require.Equal(t, "/a/grafana-agento11y-app/coding-agents", monitoringNode.Children[1].Url)
		require.True(t, monitoringNode.Children[1].IsNew)

		// Relocated out of the app, not left under it as well
		for _, child := range monitoringNode.Children[0].Children {
			require.NotEqual(t, "/a/grafana-agento11y-app/coding-agents", child.Url)
		}
	})

	t.Run("without the App Observability plugin, the asserts Application page sits between Frontend and App Observability", func(t *testing.T) {
		service := newService([]pluginstore.Plugin{assertsApp, frontendApp})

		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		treeRoot.Sort()

		monitoringNode := treeRoot.FindById(navtree.NavIDObservability)
		require.NotNil(t, monitoringNode)
		require.Len(t, monitoringNode.Children, 3)

		// Asserts "Entity graph" stays hoisted to the top, then Frontend, then the
		// asserts "Application" page (weight 5).
		require.Equal(t, "Entity graph", monitoringNode.Children[0].Text)
		require.Equal(t, "Frontend", monitoringNode.Children[1].Text)
		require.Equal(t, "Application", monitoringNode.Children[2].Text)
		require.Equal(t, "standalone-plugin-page-application", monitoringNode.Children[2].Id)
	})

	t.Run("when the App Observability plugin is present, it replaces the asserts Application page", func(t *testing.T) {
		service := newService([]pluginstore.Plugin{assertsApp, frontendApp, applicationApp})

		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		treeRoot.Sort()

		monitoringNode := treeRoot.FindById(navtree.NavIDObservability)
		require.NotNil(t, monitoringNode)

		var hasAppObservability bool
		for _, child := range monitoringNode.Children {
			// The appo11y "Application" page is shown instead of the asserts "Application" page.
			if child.Text == "Application" && child.Url == "/a/grafana-app-observability-app/" {
				hasAppObservability = true
			}
			// The asserts "Application" page must not be shown when appo11y is present.
			require.NotEqual(t, "/a/grafana-asserts-app/services", child.Url)
		}

		require.True(t, hasAppObservability, "expected the appo11y Application page to be present")
	})

	t.Run("when the App Observability plugin is present but contributes no nav node, the asserts Application page stays visible", func(t *testing.T) {
		service := newService([]pluginstore.Plugin{assertsApp, frontendApp, applicationAppNoNav})

		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		treeRoot.Sort()

		monitoringNode := treeRoot.FindById(navtree.NavIDObservability)
		require.NotNil(t, monitoringNode)

		var hasAssertsApplication bool
		for _, child := range monitoringNode.Children {
			if child.Url == "/a/grafana-asserts-app/services" {
				hasAssertsApplication = true
			}
		}
		require.True(t, hasAssertsApplication, "expected the asserts Application page to stay visible when appo11y contributes no nav node")
	})
}

func TestAddAppLinksDrilldownPruning(t *testing.T) {
	httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
	reqCtx := &contextmodel.ReqContext{SignedInUser: &user.SignedInUser{}, Context: &web.Context{Req: httpReq}}
	permissions := []ac.Permission{
		{Action: pluginaccesscontrol.ActionAppAccess, Scope: "*"},
	}

	metricsDrilldownApp := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:   "grafana-metricsdrilldown-app",
			Name: "Metrics drilldown",
			Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{
					Name:       "Metrics",
					Path:       "/a/grafana-metricsdrilldown-app/",
					Type:       "page",
					AddToNav:   true,
					DefaultNav: true,
				},
			},
		},
	}

	newService := func(pluginList []pluginstore.Plugin) ServiceImpl {
		settings := map[string]*pluginsettings.DTO{}
		for _, p := range pluginList {
			settings[p.ID] = &pluginsettings.DTO{ID: 0, OrgID: 1, PluginID: p.ID, PluginVersion: "1.0.0", Enabled: true}
		}
		service := ServiceImpl{
			log:            log.New("navtree"),
			cfg:            setting.NewCfg(),
			accessControl:  accesscontrolmock.New().WithPermissions(permissions),
			pluginSettings: &pluginsettings.FakePluginSettings{Plugins: settings},
			features:       featuremgmt.WithFeatures(),
			pluginStore:    &pluginstore.FakePluginStore{PluginList: pluginList},
		}
		// Use the production nav defaults so the test exercises the real
		// grafana-metricsdrilldown-app -> NavIDDrilldown mapping.
		service.readNavigationSettings()
		return service
	}

	// navtree.go creates this empty shell before addAppLinks runs; addPluginToSection
	// only attaches Drilldown app children to a section that already exists.
	drilldownShell := func() *navtree.NavLink {
		return &navtree.NavLink{Text: "Drilldown", Id: navtree.NavIDDrilldown}
	}

	t.Run("RemoveEmptyDrilldownSection removes the section when no Drilldown app plugin is installed", func(t *testing.T) {
		service := newService(nil)

		treeRoot := navtree.NavTreeRoot{}
		treeRoot.AddSection(drilldownShell())

		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)

		treeRoot.RemoveEmptyDrilldownSection()
		require.Nil(t, treeRoot.FindById(navtree.NavIDDrilldown))
	})

	t.Run("RemoveEmptyDrilldownSection keeps the section when a Drilldown app plugin is installed", func(t *testing.T) {
		service := newService([]pluginstore.Plugin{metricsDrilldownApp})

		treeRoot := navtree.NavTreeRoot{}
		treeRoot.AddSection(drilldownShell())

		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)

		treeRoot.RemoveEmptyDrilldownSection()
		drilldownNode := treeRoot.FindById(navtree.NavIDDrilldown)
		require.NotNil(t, drilldownNode)
		require.Len(t, drilldownNode.Children, 1)
		require.Equal(t, "Metrics", drilldownNode.Children[0].Text)
	})
}

func TestBuildDataConnectionsNavLink(t *testing.T) {
	httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
	reqCtx := &contextmodel.ReqContext{SignedInUser: &user.SignedInUser{}, Context: &web.Context{Req: httpReq}}

	t.Run("core items (add-new-connection, datasources) are added when user has ConfigurationPageAccess", func(t *testing.T) {
		service := ServiceImpl{
			cfg:           setting.NewCfg(),
			accessControl: accesscontrolmock.New().WithPermissions([]ac.Permission{{Action: datasources.ActionCreate, Scope: "*"}}),
			features:      featuremgmt.WithFeatures(),
		}

		section := service.buildDataConnectionsNavLink(reqCtx)
		require.NotNil(t, section)
		require.Len(t, section.Children, 2)
		require.Equal(t, "connections-add-new-connection", section.Children[0].Id)
		require.Equal(t, "connections-datasources", section.Children[1].Id)
	})

	t.Run("section is returned with no core children when user lacks ConfigurationPageAccess", func(t *testing.T) {
		service := ServiceImpl{
			cfg:           setting.NewCfg(),
			accessControl: accesscontrolmock.New().WithPermissions([]ac.Permission{}),
			features:      featuremgmt.WithFeatures(),
		}

		section := service.buildDataConnectionsNavLink(reqCtx)
		require.NotNil(t, section, "section must always be returned so plugins can attach children")
		require.Empty(t, section.Children)
	})

	t.Run("plugin pages under the connections section are visible to users without ConfigurationPageAccess", func(t *testing.T) {
		pluginApp := pluginstore.Plugin{
			JSONData: plugins.JSONData{
				ID:   "grafana-collector-app",
				Name: "Collector",
				Type: plugins.TypeApp,
				Includes: []*plugins.Includes{
					{
						Name:     "Collector",
						Path:     "/a/grafana-collector-app",
						Type:     "page",
						AddToNav: false,
					},
				},
			},
		}
		pluginSettings := pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
			pluginApp.ID: {ID: 0, OrgID: 1, PluginID: pluginApp.ID, PluginVersion: "1.0.0", Enabled: true},
		}}
		service := ServiceImpl{
			cfg: setting.NewCfg(),
			accessControl: accesscontrolmock.New().WithPermissions([]ac.Permission{
				{Action: pluginaccesscontrol.ActionAppAccess, Scope: "*"},
			}),
			pluginSettings: &pluginSettings,
			features:       featuremgmt.WithFeatures(),
			pluginStore: &pluginstore.FakePluginStore{
				PluginList: []pluginstore.Plugin{pluginApp},
			},
		}
		service.navigationAppPathConfig = map[string]NavigationAppConfig{
			"/a/grafana-collector-app": {SectionID: "connections"},
		}

		treeRoot := navtree.NavTreeRoot{}
		treeRoot.AddSection(service.buildDataConnectionsNavLink(reqCtx))
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)

		connectionsNode := treeRoot.FindById("connections")
		require.NotNil(t, connectionsNode)
		require.Len(t, connectionsNode.Children, 1)
		require.Equal(t, "standalone-plugin-page-/a/grafana-collector-app", connectionsNode.Children[0].Id)
	})

	t.Run("RemoveEmptyConnectionsSection removes the section when it has no children", func(t *testing.T) {
		service := ServiceImpl{
			cfg:           setting.NewCfg(),
			accessControl: accesscontrolmock.New().WithPermissions([]ac.Permission{}),
			features:      featuremgmt.WithFeatures(),
			pluginStore:   &pluginstore.FakePluginStore{},
			pluginSettings: &pluginsettings.FakePluginSettings{
				Plugins: map[string]*pluginsettings.DTO{},
			},
		}

		treeRoot := navtree.NavTreeRoot{}
		treeRoot.AddSection(service.buildDataConnectionsNavLink(reqCtx))
		require.NotNil(t, treeRoot.FindById("connections"), "section should exist before app links are applied")

		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)

		treeRoot.RemoveEmptyConnectionsSection()
		require.Nil(t, treeRoot.FindById("connections"), "empty section should be pruned")
	})
}

func TestReadingNavigationSettings(t *testing.T) {
	t.Run("Should include defaults", func(t *testing.T) {
		service := ServiceImpl{
			cfg:      setting.NewCfg(),
			features: featuremgmt.WithFeatures(),
		}

		_, _ = service.cfg.Raw.NewSection("navigation.app_sections")
		service.readNavigationSettings()

		require.Equal(t, "observability", service.navigationAppConfig["grafana-k8s-app"].SectionID)
		require.Equal(t, navtree.NavIDRoot, service.navigationAppConfig["grafana-workflows-app"].SectionID)
		require.Equal(t, int64(navtree.WeightWorkflows), service.navigationAppConfig["grafana-workflows-app"].SortWeight)

		resources := service.navigationAppConfig["grafana-unifiedresourceview-app"]
		require.Equal(t, navtree.NavIDRoot, resources.SectionID)
		require.Equal(t, int64(navtree.WeightApps-1), resources.SortWeight)
		require.Equal(t, "Resources", resources.Text)
		require.Equal(t, "gf-resources", resources.Icon)
	})

	t.Run("Can add additional overrides via ini system", func(t *testing.T) {
		service := ServiceImpl{
			cfg:      setting.NewCfg(),
			features: featuremgmt.WithFeatures(),
		}

		appSections, _ := service.cfg.Raw.NewSection("navigation.app_sections")
		appStandalonePages, _ := service.cfg.Raw.NewSection("navigation.app_standalone_pages")
		_, _ = appSections.NewKey("grafana-k8s-app", "dashboards")
		_, _ = appSections.NewKey("other-app", "admin 12")
		_, _ = appStandalonePages.NewKey("/a/grafana-k8s-app/foo", "admin 30")

		service.readNavigationSettings()

		require.Equal(t, "dashboards", service.navigationAppConfig["grafana-k8s-app"].SectionID)
		require.Equal(t, "admin", service.navigationAppConfig["other-app"].SectionID)

		require.Equal(t, int64(7), service.navigationAppConfig["grafana-k8s-app"].SortWeight)
		require.Equal(t, int64(12), service.navigationAppConfig["other-app"].SortWeight)

		require.Equal(t, "admin", service.navigationAppPathConfig["/a/grafana-k8s-app/foo"].SectionID)
		require.Equal(t, int64(30), service.navigationAppPathConfig["/a/grafana-k8s-app/foo"].SortWeight)
	})
}

func TestAddAppLinksAccessControl(t *testing.T) {
	httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
	user := &user.SignedInUser{OrgID: 1}
	reqCtx := &contextmodel.ReqContext{SignedInUser: user, Context: &web.Context{Req: httpReq}}
	catalogReadAction := "test-app1.catalog:read"

	testApp1 := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID: "test-app1", Name: "Test app1 name", Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{
					Name:       "Home",
					Path:       "/a/test-app1/home",
					Type:       "page",
					AddToNav:   true,
					DefaultNav: true,
					Role:       authlib.RoleViewer,
				},
				{
					Name:     "Catalog",
					Path:     "/a/test-app1/catalog",
					Type:     "page",
					AddToNav: true,
					Role:     authlib.RoleEditor,
					Action:   catalogReadAction,
				},
				{
					Name:     "Announcements",
					Path:     "/a/test-app1/announcements",
					Type:     "page",
					AddToNav: true,
					Role:     authlib.RoleViewer,
					Action:   pluginaccesscontrol.ActionAppAccess,
				},
			},
		},
	}

	pluginSettings := pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
		testApp1.ID: {ID: 0, OrgID: 1, PluginID: testApp1.ID, PluginVersion: "1.0.0", Enabled: true},
	}}

	cfg := setting.NewCfg()

	service := ServiceImpl{
		log:            log.New("navtree"),
		cfg:            cfg,
		accessControl:  acimpl.ProvideAccessControl(featuremgmt.WithFeatures()),
		pluginSettings: &pluginSettings,
		features:       featuremgmt.WithFeatures(),
		pluginStore: &pluginstore.FakePluginStore{
			PluginList: []pluginstore.Plugin{testApp1},
		},
	}

	t.Run("Should not see any includes with no app access", func(t *testing.T) {
		treeRoot := navtree.NavTreeRoot{}
		user.Permissions = map[int64]map[string][]string{
			1: {pluginaccesscontrol.ActionAppAccess: []string{"plugins:id:not-the-test-app1"}},
		}
		user.OrgRole = authlib.RoleNone
		service.features = featuremgmt.WithFeatures()

		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		require.Len(t, treeRoot.Children, 0)
	})
	t.Run("Should only see the announcements as a none role user with app access", func(t *testing.T) {
		treeRoot := navtree.NavTreeRoot{}
		user.Permissions = map[int64]map[string][]string{
			1: {pluginaccesscontrol.ActionAppAccess: []string{"plugins:id:test-app1"}},
		}
		user.OrgRole = authlib.RoleNone
		service.features = featuremgmt.WithFeatures()

		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		appsNode := treeRoot.FindById(navtree.NavIDApps)
		require.Len(t, appsNode.Children, 1)
		require.Equal(t, "Test app1 name", appsNode.Children[0].Text)
		require.Len(t, appsNode.Children[0].Children, 1)
		require.Equal(t, "/a/test-app1/announcements", appsNode.Children[0].Children[0].Url)
	})
	t.Run("Should now see the catalog as a viewer with catalog read", func(t *testing.T) {
		treeRoot := navtree.NavTreeRoot{}
		user.Permissions = map[int64]map[string][]string{
			1: {pluginaccesscontrol.ActionAppAccess: []string{"plugins:id:test-app1"}, catalogReadAction: []string{}},
		}
		user.OrgRole = authlib.RoleViewer
		service.features = featuremgmt.WithFeatures()

		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		appsNode := treeRoot.FindById(navtree.NavIDApps)
		require.Len(t, appsNode.Children, 1)
		require.Equal(t, "Test app1 name", appsNode.Children[0].Text)
		require.Equal(t, "/a/test-app1/home", appsNode.Children[0].Url)
		require.Len(t, appsNode.Children[0].Children, 2)
		require.Equal(t, "/a/test-app1/catalog", appsNode.Children[0].Children[0].Url)
		require.Equal(t, "/a/test-app1/announcements", appsNode.Children[0].Children[1].Url)
	})
	t.Run("Should not see the catalog include as an editor without catalog read", func(t *testing.T) {
		treeRoot := navtree.NavTreeRoot{}
		user.Permissions = map[int64]map[string][]string{
			1: {pluginaccesscontrol.ActionAppAccess: []string{"*"}},
		}
		user.OrgRole = authlib.RoleEditor
		service.features = featuremgmt.WithFeatures()

		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)
		appsNode := treeRoot.FindById(navtree.NavIDApps)
		require.Len(t, appsNode.Children, 1)
		require.Equal(t, "Test app1 name", appsNode.Children[0].Text)
		require.Equal(t, "/a/test-app1/home", appsNode.Children[0].Url)
		require.Len(t, appsNode.Children[0].Children, 1)
		require.Equal(t, "/a/test-app1/announcements", appsNode.Children[0].Children[0].Url)
	})
}

func TestReadNavigationSettingsAssistantLabel(t *testing.T) {
	service := ServiceImpl{cfg: setting.NewCfg()}

	service.readNavigationSettings()

	require.Equal(t, "AI", service.navigationAppConfig[assistantAppID].Text)
}

func TestProcessAssistantAppPlugin(t *testing.T) {
	httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
	reqCtx := &contextmodel.ReqContext{
		SignedInUser: &user.SignedInUser{OrgRole: authlib.RoleAdmin},
		Context:      &web.Context{Req: httpReq},
	}
	assistantApp := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:   assistantAppID,
			Name: "Assistant",
			Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{Name: "Home", Path: "/a/grafana-assistant-app", Type: "page", AddToNav: true, DefaultNav: true},
				{Name: "Investigations", Path: "/a/grafana-assistant-app/investigations", Type: "page", AddToNav: true},
				{Name: "Workspace", Path: "/a/grafana-assistant-app/workspace", Type: "page", AddToNav: true},
				{Name: "Automations", Path: "/a/grafana-assistant-app/automations", Type: "page", AddToNav: true},
				{Name: "Watchers", Path: "/a/grafana-assistant-app/watchers", Type: "page", AddToNav: true},
				{Name: "Search", Path: "/a/grafana-assistant-app/assistant-search", Type: "page", AddToNav: true},
				{Name: "Settings", Path: "/a/grafana-assistant-app/settings", Type: "page", AddToNav: true},
				{Name: "Pages", Path: "/a/grafana-assistant-app/pages", Type: "page", AddToNav: true},
				{Name: "Irrelevant", Path: "/a/grafana-assistant-app/irrelevant", Type: "page", AddToNav: true},
			},
		},
	}

	cloudChildPaths := []string{
		"/a/grafana-assistant-app/investigations",
		"/a/grafana-assistant-app/workspace",
		"/a/grafana-assistant-app/automations",
		"/a/grafana-assistant-app/watchers",
		"/a/grafana-assistant-app/assistant-search",
		"/a/grafana-assistant-app/settings",
		"/a/grafana-assistant-app/pages",
		"/a/grafana-assistant-app/irrelevant",
	}
	ossChildPaths := []string{
		"/a/grafana-assistant-app/workspace",
		"/a/grafana-assistant-app/settings",
	}

	for _, tt := range []struct {
		name           string
		cfg            *setting.Cfg
		jsonData       map[string]any
		omitSettings   bool
		wantChildPaths []string
	}{
		{
			name:           "unset ossMode on OSS Grafana only includes supported OSS entries",
			jsonData:       map[string]any{},
			wantChildPaths: ossChildPaths,
		},
		{
			name:           "ossMode only includes supported OSS entries",
			jsonData:       map[string]any{"ossMode": true},
			wantChildPaths: ossChildPaths,
		},
		{
			name:           "ossMode false includes all entries",
			jsonData:       map[string]any{"ossMode": false},
			wantChildPaths: cloudChildPaths,
		},
		{
			name:           "Enterprise includes all entries when ossMode is false",
			cfg:            &setting.Cfg{IsEnterprise: true},
			jsonData:       map[string]any{"ossMode": false},
			wantChildPaths: cloudChildPaths,
		},
		{
			name:           "Enterprise ossMode only includes supported OSS entries",
			cfg:            &setting.Cfg{IsEnterprise: true},
			jsonData:       map[string]any{"ossMode": true},
			wantChildPaths: ossChildPaths,
		},
		{
			name:           "unset ossMode on Enterprise includes all entries",
			cfg:            &setting.Cfg{IsEnterprise: true},
			jsonData:       map[string]any{},
			wantChildPaths: cloudChildPaths,
		},
		{
			name:           "unset ossMode on Cloud includes all entries",
			cfg:            &setting.Cfg{StackID: "1"},
			jsonData:       map[string]any{},
			wantChildPaths: cloudChildPaths,
		},
		{
			name:           "missing plugin settings on Enterprise includes all entries",
			cfg:            &setting.Cfg{IsEnterprise: true},
			omitSettings:   true,
			wantChildPaths: cloudChildPaths,
		},
		{
			name: "Trial mode only includes the homepage, workspace and pages",
			jsonData: map[string]any{
				"trialMode": true,
				"ossMode":   true,
			},
			wantChildPaths: []string{
				"/a/grafana-assistant-app/workspace",
				"/a/grafana-assistant-app/pages",
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.cfg
			if cfg == nil {
				cfg = setting.NewCfg()
			}
			plugins := map[string]*pluginsettings.DTO{}
			if !tt.omitSettings {
				plugins[assistantAppID] = &pluginsettings.DTO{OrgID: 1, PluginID: assistantAppID, JSONData: tt.jsonData}
			}
			service := ServiceImpl{
				cfg:            cfg,
				accessControl:  acimpl.ProvideAccessControl(featuremgmt.WithFeatures()),
				pluginSettings: &pluginsettings.FakePluginSettings{Plugins: plugins},
			}
			treeRoot := navtree.NavTreeRoot{}
			service.processAppPlugin(assistantApp, reqCtx, &treeRoot)
			appLink := treeRoot.FindById("plugin-page-" + assistantAppID)

			require.NotNil(t, appLink)
			require.Equal(t, "/a/grafana-assistant-app", appLink.Url)
			require.Len(t, appLink.Children, len(tt.wantChildPaths))
			for i, wantPath := range tt.wantChildPaths {
				require.Equal(t, wantPath, appLink.Children[i].Url)
			}
		})
	}
}

func TestAssistantPagesTopLevelNavigation(t *testing.T) {
	setupOpenFeatureFlag(t, featuremgmt.FlagGrafanaPluginPathNesting, true)
	for _, tt := range []struct {
		name      string
		ossMode   bool
		trialMode bool
		hasRead   bool
		wantPages bool
	}{
		{name: "cloud", hasRead: true, wantPages: true},
		{name: "OSS", hasRead: true, ossMode: true},
		{name: "trial", hasRead: true, trialMode: true, wantPages: true},
		{name: "without access", hasRead: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := setting.NewCfg()
			cfg.AppSubURL = "/grafana"
			permissions := []ac.Permission{}
			if tt.hasRead {
				permissions = append(permissions, ac.Permission{Action: "assistant.ext.grafana.app/pages:get"})
			}
			service := ServiceImpl{
				cfg:           cfg,
				log:           log.New("navtree"),
				accessControl: accesscontrolmock.New().WithPermissions(permissions),
				pluginSettings: &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
					assistantAppID: {JSONData: map[string]any{"ossMode": tt.ossMode, "trialMode": tt.trialMode}},
				}},
			}
			service.readNavigationSettings()
			httpReq, err := http.NewRequest(http.MethodGet, "/", nil)
			require.NoError(t, err)
			reqCtx := &contextmodel.ReqContext{
				SignedInUser: &user.SignedInUser{OrgRole: authlib.RoleViewer},
				Context:      &web.Context{Req: httpReq},
			}
			plugin := pluginstore.Plugin{JSONData: plugins.JSONData{
				ID:   assistantAppID,
				Type: plugins.TypeApp,
				Includes: []*plugins.Includes{
					{Name: "Assistant", Path: "/a/grafana-assistant-app/workspace", Type: "page", AddToNav: true},
					{Name: "Templates", Path: "/a/grafana-assistant-app/pages/templates", Type: "page", AddToNav: true, Action: "assistant.ext.grafana.app/pages:get"},
					{Name: "Pages", Path: "/a/grafana-assistant-app/pages", Icon: "file-alt", Type: "page", AddToNav: true, Action: "assistant.ext.grafana.app/pages:get"},
				},
			}}
			dashboards := &navtree.NavLink{Id: navtree.NavIDDashboards, SortWeight: navtree.WeightDashboard}
			explore := &navtree.NavLink{Id: navtree.NavIDExplore, SortWeight: navtree.WeightExplore}
			tree := navtree.NavTreeRoot{Children: []*navtree.NavLink{dashboards, explore}}
			service.processAppPlugin(plugin, reqCtx, &tree)
			ai := tree.FindById("plugin-page-" + assistantAppID)
			require.NotNil(t, ai)
			require.Len(t, ai.Children, 1)
			require.Equal(t, "Assistant", ai.Children[0].Text)
			pages := tree.FindByURL("/grafana/a/grafana-assistant-app/pages")
			if !tt.wantPages {
				require.Nil(t, pages)
				require.Nil(t, tree.FindByURL("/grafana/a/grafana-assistant-app/pages/templates"))
				return
			}
			require.NotNil(t, pages)
			require.Contains(t, tree.Children, pages)
			require.Equal(t, "Pages", pages.Text)
			require.Equal(t, "pages", pages.Icon)
			require.True(t, pages.IsNew)
			require.Equal(t, assistantAppID, pages.PluginID)
			require.Len(t, pages.Children, 1)
			require.Equal(t, "Templates", pages.Children[0].Text)
			require.Equal(t, "/grafana/a/grafana-assistant-app/pages/templates", pages.Children[0].Url)
			tree.Sort()
			require.Equal(t, []*navtree.NavLink{dashboards, pages, explore, ai}, tree.Children)
		})
	}
}

func TestUnifiedResourceViewTopLevelNavigation(t *testing.T) {
	resourcesApp := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:   unifiedResourceViewAppID,
			Name: "Browse resources",
			Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{Name: "Resources", Path: "/a/grafana-unifiedresourceview-app/resources", Type: "page", AddToNav: true, DefaultNav: true},
			},
		},
	}

	// Has no placement of its own, so it lands in More apps.
	otherApp := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID:   "some-other-app",
			Name: "Other app",
			Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{Name: "Home", Path: "/a/some-other-app/home", Type: "page", AddToNav: true, DefaultNav: true},
			},
		},
	}

	newService := func(installed ...pluginstore.Plugin) ServiceImpl {
		cfg := setting.NewCfg()
		cfg.AppSubURL = "/grafana"
		settings := map[string]*pluginsettings.DTO{}
		for _, p := range installed {
			settings[p.ID] = &pluginsettings.DTO{OrgID: 1, PluginID: p.ID, Enabled: true}
		}
		service := ServiceImpl{
			log:            log.New("navtree"),
			cfg:            cfg,
			accessControl:  accesscontrolmock.New().WithPermissions([]ac.Permission{{Action: pluginaccesscontrol.ActionAppAccess, Scope: "*"}}),
			pluginSettings: &pluginsettings.FakePluginSettings{Plugins: settings},
			features:       featuremgmt.WithFeatures(),
			pluginStore:    &pluginstore.FakePluginStore{PluginList: installed},
		}
		service.readNavigationSettings()
		return service
	}

	httpReq, err := http.NewRequest(http.MethodGet, "/", nil)
	require.NoError(t, err)
	reqCtx := &contextmodel.ReqContext{SignedInUser: &user.SignedInUser{}, Context: &web.Context{Req: httpReq}}

	newTree := func() (*navtree.NavTreeRoot, *navtree.NavLink, *navtree.NavLink) {
		starred := &navtree.NavLink{Id: "starred", SortWeight: navtree.WeightSavedItems}
		dashboards := &navtree.NavLink{Id: navtree.NavIDDashboards, SortWeight: navtree.WeightDashboard}
		return &navtree.NavTreeRoot{Children: []*navtree.NavLink{dashboards, starred}}, starred, dashboards
	}

	t.Run("is a childless top-level link placed directly above More apps when the app is installed", func(t *testing.T) {
		service := newService(resourcesApp, otherApp)
		tree, starred, dashboards := newTree()
		require.NoError(t, service.addAppLinks(tree, reqCtx))

		resources := tree.FindById("plugin-page-" + unifiedResourceViewAppID)
		require.NotNil(t, resources)
		require.Contains(t, tree.Children, resources)
		require.Equal(t, "Resources", resources.Text)
		require.Equal(t, "gf-resources", resources.Icon)
		require.Equal(t, unifiedResourceViewAppID, resources.PluginID)
		require.Equal(t, "/grafana/a/grafana-unifiedresourceview-app/resources", resources.Url)
		require.Empty(t, resources.Children)

		moreApps := tree.FindById(navtree.NavIDApps)
		require.NotNil(t, moreApps)
		require.Len(t, moreApps.Children, 1)
		require.Equal(t, "plugin-page-some-other-app", moreApps.Children[0].Id)

		tree.Sort()
		require.Equal(t, []*navtree.NavLink{starred, dashboards, resources, moreApps}, tree.Children)
	})

	t.Run("adds nothing, and no empty More apps section, when the app is not installed", func(t *testing.T) {
		service := newService()
		tree, starred, dashboards := newTree()
		require.NoError(t, service.addAppLinks(tree, reqCtx))

		tree.Sort()
		require.Equal(t, []*navtree.NavLink{starred, dashboards}, tree.Children)
		require.Nil(t, tree.FindById("plugin-page-"+unifiedResourceViewAppID))
		require.Nil(t, tree.FindById(navtree.NavIDApps))
	})
}

func TestNestMaintenanceWindowsUnderSLO(t *testing.T) {
	httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
	reqCtx := &contextmodel.ReqContext{SignedInUser: &user.SignedInUser{}, Context: &web.Context{Req: httpReq}}
	permissions := []ac.Permission{
		{Action: pluginaccesscontrol.ActionAppAccess, Scope: "*"},
	}

	sloApp := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID: "grafana-slo-app", Name: "SLO", Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{Name: "Home", Path: "/a/grafana-slo-app/home", Type: "page", AddToNav: true, DefaultNav: true},
				{Name: "Manage SLOs", Path: "/a/grafana-slo-app/manage-slos", Type: "page", AddToNav: true},
			},
		},
	}
	mwApp := pluginstore.Plugin{
		JSONData: plugins.JSONData{
			ID: "grafana-maintenancewindows-app", Name: "Maintenance windows", Type: plugins.TypeApp,
			Includes: []*plugins.Includes{
				{Name: "Maintenance windows", Path: "/a/grafana-maintenancewindows-app/maintenance-windows", Type: "page", AddToNav: true, DefaultNav: true},
			},
		},
	}

	newService := func(plugins ...pluginstore.Plugin) ServiceImpl {
		ps := map[string]*pluginsettings.DTO{}
		list := make([]pluginstore.Plugin, 0, len(plugins))
		for _, p := range plugins {
			ps[p.ID] = &pluginsettings.DTO{OrgID: 1, PluginID: p.ID, PluginVersion: "1.0.0", Enabled: true}
			list = append(list, p)
		}
		return ServiceImpl{
			log:            log.New("navtree"),
			cfg:            setting.NewCfg(),
			accessControl:  accesscontrolmock.New().WithPermissions(permissions),
			pluginSettings: &pluginsettings.FakePluginSettings{Plugins: ps},
			features:       featuremgmt.WithFeatures(),
			pluginStore:    &pluginstore.FakePluginStore{PluginList: list},
			navigationAppConfig: map[string]NavigationAppConfig{
				"grafana-slo-app": {SectionID: navtree.NavIDRoot},
			},
		}
	}

	t.Run("Should nest Maintenance Windows under SLO when both are enabled", func(t *testing.T) {
		service := newService(sloApp, mwApp)
		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)

		require.Nil(t, treeRoot.FindById("plugin-page-grafana-maintenancewindows-app"))

		sloNode := treeRoot.FindById("plugin-page-grafana-slo-app")
		require.NotNil(t, sloNode)
		mwChild := navtree.FindByURL(sloNode.Children, "/a/grafana-maintenancewindows-app/maintenance-windows")
		require.NotNil(t, mwChild)
		require.Equal(t, mwApp.Name, mwChild.Text)
		require.Equal(t, "grafana-maintenancewindows-app", mwChild.PluginID)
		require.Equal(t, "standalone-plugin-page-grafana-maintenancewindows-app", mwChild.Id)
		require.False(t, mwChild.IsNew)

		require.Nil(t, treeRoot.FindById(navtree.NavIDApps))
	})

	t.Run("Should keep Maintenance Windows as its own app when SLO is not enabled", func(t *testing.T) {
		service := newService(mwApp)
		treeRoot := navtree.NavTreeRoot{}
		err := service.addAppLinks(&treeRoot, reqCtx)
		require.NoError(t, err)

		require.Nil(t, treeRoot.FindById("plugin-page-grafana-slo-app"))
		mwNode := treeRoot.FindById("plugin-page-grafana-maintenancewindows-app")
		require.NotNil(t, mwNode)
		require.Equal(t, mwApp.Name, mwNode.Text)
		require.False(t, mwNode.IsNew)
	})
}

// setupOpenFeatureFlag sets a global OpenFeature provider for the duration of the
// test, guarded by a mutex so flag-dependent tests don't race on the shared client.
// The mutex is declared in navtree_test.go and shared across the package.
func setupOpenFeatureFlag(t *testing.T, flag string, value bool) {
	t.Helper()
	openfeatureTestMutex.Lock()

	provider, err := featuremgmt.CreateStaticProviderWithStandardFlags(map[string]memprovider.InMemoryFlag{
		flag: setting.NewInMemoryFlag(flag, value),
	})
	require.NoError(t, err)
	require.NoError(t, openfeature.SetProviderAndWait(provider))

	t.Cleanup(func() {
		_ = openfeature.SetProviderAndWait(openfeature.NoopProvider{})
		openfeatureTestMutex.Unlock()
	})
}

// setupOpenFeatureFlags is setupOpenFeatureFlag for more than one flag at once.
func setupOpenFeatureFlags(t *testing.T, flags map[string]bool) {
	t.Helper()
	openfeatureTestMutex.Lock()

	inMemFlags := make(map[string]memprovider.InMemoryFlag, len(flags))
	for flag, value := range flags {
		inMemFlags[flag] = setting.NewInMemoryFlag(flag, value)
	}
	provider, err := featuremgmt.CreateStaticProviderWithStandardFlags(inMemFlags)
	require.NoError(t, err)
	require.NoError(t, openfeature.SetProviderAndWait(provider))

	t.Cleanup(func() {
		_ = openfeature.SetProviderAndWait(openfeature.NoopProvider{})
		openfeatureTestMutex.Unlock()
	})
}

// TestAddAppLinks_AvailableFlag covers the actual wiring from hasAccessToInclude
// to evaluateAvailable via a real addAppLinks call — availableflag_test.go only
// exercises evaluateAvailable in isolation, so a broken wire-up there would pass
// every existing test without this.
func TestAddAppLinks_AvailableFlag(t *testing.T) {
	httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
	reqCtx := &contextmodel.ReqContext{SignedInUser: &user.SignedInUser{}, Context: &web.Context{Req: httpReq}}
	permissions := []ac.Permission{{Action: pluginaccesscontrol.ActionAppAccess, Scope: "*"}}

	mustAvailable := func(t *testing.T, jsonValue string) *plugins.FlagExpr {
		t.Helper()
		var f plugins.FlagExpr
		require.NoError(t, json.Unmarshal([]byte(jsonValue), &f))
		return &f
	}

	newService := func(gatedInclude *plugins.Includes) ServiceImpl {
		testApp := pluginstore.Plugin{
			JSONData: plugins.JSONData{
				ID:   "test-gated-app",
				Name: "Test gated app",
				Type: plugins.TypeApp,
				Includes: []*plugins.Includes{
					{Name: "Always visible", Path: "/a/test-gated-app/always", Type: "page", AddToNav: true},
					gatedInclude,
				},
			},
		}
		return ServiceImpl{
			log:           log.New("navtree"),
			cfg:           setting.NewCfg(),
			accessControl: accesscontrolmock.New().WithPermissions(permissions),
			pluginSettings: &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
				testApp.ID: {ID: 0, OrgID: 1, PluginID: testApp.ID, PluginVersion: "1.0.0", Enabled: true},
			}},
			features: featuremgmt.WithFeatures(),
			pluginStore: &pluginstore.FakePluginStore{
				PluginList: []pluginstore.Plugin{testApp},
			},
		}
	}

	t.Run("include with available:false is hidden, sibling stays visible", func(t *testing.T) {
		setupOpenFeatureFlag(t, featuremgmt.FlagGrafanaPluginNavAvailability, true)
		service := newService(&plugins.Includes{
			Name: "Gated", Path: "/a/test-gated-app/gated", Type: "page", AddToNav: true,
			Available: mustAvailable(t, `false`),
		})

		treeRoot := navtree.NavTreeRoot{}
		require.NoError(t, service.addAppLinks(&treeRoot, reqCtx))

		appNode := treeRoot.FindById("plugin-page-test-gated-app")
		require.NotNil(t, appNode)
		require.Len(t, appNode.Children, 1)
		require.Equal(t, "Always visible", appNode.Children[0].Text)
	})

	t.Run("include with available:true is shown alongside its sibling", func(t *testing.T) {
		setupOpenFeatureFlag(t, featuremgmt.FlagGrafanaPluginNavAvailability, true)
		service := newService(&plugins.Includes{
			Name: "Gated", Path: "/a/test-gated-app/gated", Type: "page", AddToNav: true,
			Available: mustAvailable(t, `true`),
		})

		treeRoot := navtree.NavTreeRoot{}
		require.NoError(t, service.addAppLinks(&treeRoot, reqCtx))

		appNode := treeRoot.FindById("plugin-page-test-gated-app")
		require.NotNil(t, appNode)
		require.Len(t, appNode.Children, 2)
	})

	t.Run("bare flag key that can't be resolved fails closed", func(t *testing.T) {
		setupOpenFeatureFlags(t, map[string]bool{
			featuremgmt.FlagGrafanaPluginNavAvailability: true,
			"test.someUnrelatedFlag":                     true,
		})
		service := newService(&plugins.Includes{
			Name: "Gated", Path: "/a/test-gated-app/gated", Type: "page", AddToNav: true,
			Available: mustAvailable(t, `"test.unregisteredFlag"`),
		})

		treeRoot := navtree.NavTreeRoot{}
		require.NoError(t, service.addAppLinks(&treeRoot, reqCtx))

		appNode := treeRoot.FindById("plugin-page-test-gated-app")
		require.NotNil(t, appNode)
		require.Len(t, appNode.Children, 1)
	})

	t.Run("available is ignored while the rollout toggle is off, even when set to false", func(t *testing.T) {
		service := newService(&plugins.Includes{
			Name: "Gated", Path: "/a/test-gated-app/gated", Type: "page", AddToNav: true,
			Available: mustAvailable(t, `false`),
		})

		treeRoot := navtree.NavTreeRoot{}
		require.NoError(t, service.addAppLinks(&treeRoot, reqCtx))

		appNode := treeRoot.FindById("plugin-page-test-gated-app")
		require.NotNil(t, appNode)
		require.Len(t, appNode.Children, 2, "the capability should be fully inert until grafana.pluginNavAvailability is on")
	})

	t.Run("include with no available field is unaffected", func(t *testing.T) {
		service := newService(&plugins.Includes{
			Name: "Gated", Path: "/a/test-gated-app/gated", Type: "page", AddToNav: true,
		})

		treeRoot := navtree.NavTreeRoot{}
		require.NoError(t, service.addAppLinks(&treeRoot, reqCtx))

		appNode := treeRoot.FindById("plugin-page-test-gated-app")
		require.NotNil(t, appNode)
		require.Len(t, appNode.Children, 2)
	})
}

func TestNestPluginIncludesByPath(t *testing.T) {
	httpReq, _ := http.NewRequest(http.MethodGet, "", nil)
	reqCtx := &contextmodel.ReqContext{SignedInUser: &user.SignedInUser{}, Context: &web.Context{Req: httpReq}}
	permissions := []ac.Permission{{Action: pluginaccesscontrol.ActionAppAccess, Scope: "*"}}

	newService := func(includes ...*plugins.Includes) ServiceImpl {
		app := pluginstore.Plugin{
			JSONData: plugins.JSONData{ID: "nesting-app", Name: "Nesting App", Type: plugins.TypeApp, Includes: includes},
		}
		return ServiceImpl{
			log:            log.New("navtree"),
			cfg:            setting.NewCfg(),
			accessControl:  accesscontrolmock.New().WithPermissions(permissions),
			pluginSettings: &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{app.ID: {OrgID: 1, PluginID: app.ID, PluginVersion: "1.0.0", Enabled: true}}},
			features:       featuremgmt.WithFeatures(),
			pluginStore:    &pluginstore.FakePluginStore{PluginList: []pluginstore.Plugin{app}},
		}
	}

	buildAppNode := func(t *testing.T, service ServiceImpl) *navtree.NavLink {
		t.Helper()
		treeRoot := navtree.NavTreeRoot{}
		require.NoError(t, service.addAppLinks(&treeRoot, reqCtx))
		appNode := treeRoot.FindById("plugin-page-nesting-app")
		require.NotNil(t, appNode)
		return appNode
	}

	page := func(name, path string) *plugins.Includes {
		return &plugins.Includes{Name: name, Path: path, Type: "page", AddToNav: true}
	}

	for _, tt := range []struct {
		name     string
		enabled  bool
		section  string
		override bool
	}{
		{name: "root", enabled: true, section: navtree.NavIDRoot},
		{name: "section", enabled: true, section: navtree.NavIDCfg},
		{name: "overridden core page", enabled: true, section: navtree.NavIDCfg, override: true},
		{name: "flag disabled", section: navtree.NavIDRoot},
		{name: "missing section", enabled: true, section: "missing"},
	} {
		t.Run("standalone parent/"+tt.name, func(t *testing.T) {
			setupOpenFeatureFlag(t, featuremgmt.FlagGrafanaPluginPathNesting, tt.enabled)
			service := newService(
				page("Usage", "/a/nesting-app/settings/usage"),
				page("Settings", "/a/nesting-app/settings"),
			)
			service.navigationAppPathConfig = map[string]NavigationAppConfig{
				"/a/nesting-app/settings": {SectionID: tt.section},
			}
			section := &navtree.NavLink{Id: navtree.NavIDCfg}
			if tt.override {
				section.Children = []*navtree.NavLink{{Url: "/a/nesting-app/settings", Text: "Core settings"}}
			}
			tree := navtree.NavTreeRoot{Children: []*navtree.NavLink{section}}
			require.NoError(t, service.addAppLinks(&tree, reqCtx))
			parent := tree.FindByURL("/a/nesting-app/settings")
			app := tree.FindById("plugin-page-nesting-app")
			if tt.section == "missing" || !tt.enabled {
				require.NotNil(t, app)
				require.Len(t, app.Children, 1)
				require.Equal(t, "Usage", app.Children[0].Text)
				if parent != nil {
					require.Empty(t, parent.Children)
				}
				return
			}
			require.NotNil(t, parent)
			require.Nil(t, app)
			require.Len(t, parent.Children, 1)
			require.Equal(t, "/a/nesting-app/settings/usage", parent.Children[0].Url)
			if tt.section == navtree.NavIDRoot {
				require.Contains(t, tree.Children, parent)
			} else {
				require.Len(t, section.Children, 1)
				require.Same(t, parent, section.Children[0])
			}
		})
	}

	t.Run("nests a page under its path-ancestor, regardless of include order", func(t *testing.T) {
		setupOpenFeatureFlag(t, featuremgmt.FlagGrafanaPluginPathNesting, true)
		// Child declared before parent to prove resolution is order-independent.
		service := newService(
			page("Usage", "/a/nesting-app/settings/usage"),
			page("Settings", "/a/nesting-app/settings"),
		)
		appNode := buildAppNode(t, service)

		require.Len(t, appNode.Children, 1)
		require.Equal(t, "Settings", appNode.Children[0].Text)
		require.Len(t, appNode.Children[0].Children, 1)
		require.Equal(t, "Usage", appNode.Children[0].Children[0].Text)
	})

	t.Run("attaches to the nearest ancestor when an intermediate level is missing", func(t *testing.T) {
		setupOpenFeatureFlag(t, featuremgmt.FlagGrafanaPluginPathNesting, true)
		// No "/settings" include, so Usage falls back to the app section.
		service := newService(page("Usage", "/a/nesting-app/settings/usage"))
		appNode := buildAppNode(t, service)

		require.Len(t, appNode.Children, 1)
		require.Equal(t, "Usage", appNode.Children[0].Text)
	})

	t.Run("does not nest across partial segment matches", func(t *testing.T) {
		setupOpenFeatureFlag(t, featuremgmt.FlagGrafanaPluginPathNesting, true)
		service := newService(
			page("Settings", "/a/nesting-app/settings"),
			page("Settings advanced", "/a/nesting-app/settings-advanced"),
		)
		appNode := buildAppNode(t, service)

		// settings-advanced is a string prefix of neither — both stay top-level.
		require.Len(t, appNode.Children, 2)
	})

	t.Run("matches path ignoring any query string", func(t *testing.T) {
		setupOpenFeatureFlag(t, featuremgmt.FlagGrafanaPluginPathNesting, true)
		service := newService(
			page("Settings", "/a/nesting-app/settings"),
			page("Usage", "/a/nesting-app/settings/usage?tab=daily"),
		)
		appNode := buildAppNode(t, service)

		require.Len(t, appNode.Children, 1)
		require.Equal(t, "Settings", appNode.Children[0].Text)
		require.Len(t, appNode.Children[0].Children, 1)
		require.Equal(t, "Usage", appNode.Children[0].Children[0].Text)
	})

	t.Run("dashboards never nest and stay under the app", func(t *testing.T) {
		setupOpenFeatureFlag(t, featuremgmt.FlagGrafanaPluginPathNesting, true)
		service := newService(
			page("Settings", "/a/nesting-app/settings"),
			page("Usage", "/a/nesting-app/settings/usage"),
			&plugins.Includes{Name: "Overview", Type: "dashboard", UID: "abc123", AddToNav: true},
		)
		appNode := buildAppNode(t, service)

		// Settings (with nested Usage) + the dashboard, both top-level.
		require.Len(t, appNode.Children, 2)
		require.NotNil(t, navtree.FindByURL(appNode.Children, "/d/abc123"))
	})

	t.Run("stays flat when the flag is disabled", func(t *testing.T) {
		// No provider set — the flag defaults to false, preserving current behaviour.
		service := newService(
			page("Usage", "/a/nesting-app/settings/usage"),
			page("Settings", "/a/nesting-app/settings"),
		)
		appNode := buildAppNode(t, service)

		require.Len(t, appNode.Children, 2)
	})
}

func TestAssistantPagesCreateAction(t *testing.T) {
	const readAction = "assistant.ext.grafana.app/pages:get"
	const createAction = "assistant.ext.grafana.app/pages:create"

	for _, tt := range []struct {
		name        string
		permissions map[string][]string
		jsonData    map[string]any
		subURL      string
		omitPages   bool
		hidePages   bool
		wantAction  bool
	}{
		{name: "page creator", permissions: map[string][]string{readAction: {}, createAction: {}}, wantAction: true},
		{name: "read only", permissions: map[string][]string{readAction: {}}},
		{name: "no page access", permissions: map[string][]string{createAction: {}}},
		{name: "no permissions"},
		{name: "plugin without Pages", permissions: map[string][]string{readAction: {}, createAction: {}}, omitPages: true},
		{name: "Pages not in navigation", permissions: map[string][]string{readAction: {}, createAction: {}}, hidePages: true},
		{name: "OSS mode", permissions: map[string][]string{readAction: {}, createAction: {}}, jsonData: map[string]any{"ossMode": true}},
		{name: "trial mode", permissions: map[string][]string{readAction: {}, createAction: {}}, jsonData: map[string]any{"trialMode": true}, wantAction: true},
		{name: "Grafana subpath", permissions: map[string][]string{readAction: {}, createAction: {}}, subURL: "/grafana", wantAction: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			httpReq, err := http.NewRequest(http.MethodGet, "/", nil)
			require.NoError(t, err)
			reqCtx := &contextmodel.ReqContext{
				SignedInUser: &user.SignedInUser{
					OrgID:       1,
					OrgRole:     authlib.RoleViewer,
					Permissions: map[int64]map[string][]string{1: tt.permissions},
				},
				Context: &web.Context{Req: httpReq},
			}
			app := pluginstore.Plugin{JSONData: plugins.JSONData{
				ID: assistantAppID, Name: "Assistant", Type: plugins.TypeApp,
			}}
			if !tt.omitPages {
				app.Includes = []*plugins.Includes{{
					Name: "Pages", Path: assistantAppHomePath + "/pages", Type: "page",
					AddToNav: !tt.hidePages, Action: readAction,
				}}
			}
			cfg := setting.NewCfg()
			cfg.IsEnterprise = true
			cfg.AppSubURL = tt.subURL
			service := ServiceImpl{
				cfg:           cfg,
				log:           log.New("navtree"),
				accessControl: acimpl.ProvideAccessControl(featuremgmt.WithFeatures()),
				pluginSettings: &pluginsettings.FakePluginSettings{Plugins: map[string]*pluginsettings.DTO{
					assistantAppID: {OrgID: 1, PluginID: assistantAppID, JSONData: tt.jsonData},
				}},
			}
			treeRoot := navtree.NavTreeRoot{}
			service.processAppPlugin(app, reqCtx, &treeRoot)
			action := treeRoot.FindById("assistant/pages/new")
			if !tt.wantAction {
				require.Nil(t, action)
				return
			}
			require.NotNil(t, action)
			require.Equal(t, "New Grafana Page", action.Text)
			require.Equal(t, tt.subURL+assistantAppHomePath+"/pages/new", action.Url)
			require.Equal(t, "plus", action.Icon)
			require.Empty(t, action.PluginID)
			require.True(t, action.IsCreateAction)
			require.True(t, action.HideFromTabs)
			appLink := treeRoot.FindById("plugin-page-" + assistantAppID)
			require.Len(t, appLink.Children, 1)
			require.Equal(t, "Pages", appLink.Children[0].Text)
			require.Equal(t, []*navtree.NavLink{action}, appLink.Children[0].Children)
		})
	}
}
