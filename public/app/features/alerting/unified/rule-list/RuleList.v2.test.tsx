import { HttpResponse, http } from 'msw';
import { act, render, screen, testWithFeatureToggles, waitFor } from 'test/test-utils';
import { byRole, byTestId } from 'testing-library-selector';

import { OrgRole } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import {
  EchoEventType,
  config,
  getEchoSrv,
  setPluginComponentsHook,
  setPluginLinksHook,
  setReturnToPreviousHook,
} from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { mockComboboxRect } from '@grafana/test-utils';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { AccessControlAction } from 'app/types/accessControl';

import { setupMswServer } from '../mockApi';
import { grantUserPermissions, grantUserRole, mockDataSource } from '../mocks';
import { setGrafanaPromRules, setGrafanaRuleGroupExportResolver } from '../mocks/server/configure';
import { alertingFactory } from '../mocks/server/db';
import { addAlertRulesTab } from '../navigation/extensions';
import { type RulesFilter } from '../search/rulesSearchParser';
import { setupDataSources } from '../testSetup/datasources';
import { setupPrometheusAlertingPlugin } from '../testSetup/prometheusAlertingPlugin';

import RuleListPage, { RuleListActions } from './RuleList.v2';
import { loadDefaultSavedSearch } from './filter/useSavedSearches';

// This tests only checks if proper components are rendered, so we mock them
// Both FilterView and GroupedView are tested in their own tests
jest.mock('./FilterView', () => ({
  FilterView: () => <div data-testid="filter-view">Filter View</div>,
}));

jest.mock('./GroupedView', () => ({
  GroupedView: () => <div data-testid="grouped-view">Grouped View</div>,
}));

jest.mock('./filter/useSavedSearches', () => ({
  ...jest.requireActual('./filter/useSavedSearches'),
  loadDefaultSavedSearch: jest.fn(),
  useSavedSearches: jest.fn(() => ({
    savedSearches: [],
    isLoading: false,
    saveSearch: jest.fn(),
    renameSearch: jest.fn(),
    deleteSearch: jest.fn(),
    setDefaultSearch: jest.fn(),
  })),
}));

const loadDefaultSavedSearchMock = loadDefaultSavedSearch as jest.MockedFunction<typeof loadDefaultSavedSearch>;

beforeEach(() => {
  loadDefaultSavedSearchMock.mockResolvedValue(null);
  // Clear session storage to ensure clean state for each test
  // This prevents the "visited" flag from affecting subsequent tests
  sessionStorage.clear();
  // Set the visited flag for non-default-search tests to prevent the hook from trying to load
  sessionStorage.setItem('grafana.alerting.ruleList.visited', 'true');
});

const ui = {
  filterView: byTestId('filter-view'),
  groupedView: byTestId('grouped-view'),
  modeSelector: {
    grouped: byRole('radio', { name: /grouped/i }),
    list: byRole('radio', { name: /list/i }),
  },
  searchInput: byTestId(selectors.pages.Alerting.searchInput),
};

setPluginLinksHook(() => ({ links: [], isLoading: false }));
setReturnToPreviousHook(() => () => {});
setPluginComponentsHook(() => ({ components: [], isLoading: false }));

grantUserPermissions([AccessControlAction.AlertingRuleExternalRead]);
testWithFeatureToggles({ enable: ['alertingListViewV2'] });

const server = setupMswServer();

const IMPORT_WIZARD_FLAGS = {
  [FlagKeys.AlertingMigrationWizardUI]: true,
  [FlagKeys.AlertingImportAlertmanagerAPI]: true,
};

const initialDataSources = [
  alertingFactory.dataSource.build({ name: 'Mimir', uid: 'mimir' }),
  alertingFactory.dataSource.build({ name: 'Prometheus', uid: 'prometheus' }),
];

describe('Alert quality banner', () => {
  const banner = byRole('status', { name: 'Alert rule quality is now available in preview' });
  const openButton = byRole('link', { name: 'Explore alert quality' });
  const dismissedKey = `grafana.alerting.alert_quality_banner.dismissed-org-${config.bootData.user.orgId}`;
  const otherOrgDismissedKey = `grafana.alerting.alert_quality_banner.dismissed-org-${config.bootData.user.orgId + 1}`;
  const originalAppSubUrl = config.appSubUrl;
  let unregisterTab: () => void;
  let addEventSpy: jest.SpyInstance;

  beforeEach(() => {
    addEventSpy = jest.spyOn(getEchoSrv(), 'addEvent');
    unregisterTab = addAlertRulesTab({
      id: 'alert-rules-quality',
      text: 'Alert quality',
      url: '/alerting/list/quality',
    });
    localStorage.removeItem(dismissedKey);
    localStorage.removeItem(otherOrgDismissedKey);
  });

  afterEach(() => {
    addEventSpy.mockRestore();
    unregisterTab();
    localStorage.removeItem(dismissedKey);
    localStorage.removeItem(otherOrgDismissedKey);
    config.appSubUrl = originalAppSubUrl;
  });

  it.each(['', '/grafana'])('links to Alert quality with app subpath "%s"', async (appSubUrl) => {
    config.appSubUrl = appSubUrl;
    render(<RuleListPage />);

    expect(await openButton.find()).toHaveAttribute('href', `${appSubUrl}/alerting/list/quality`);
    expect(banner.get()).toHaveTextContent(
      'Find rules with missing labels and annotations. ' +
        'Enforce label and annotation requirements by team or globally to keep future rules compliant.'
    );
  });

  it('does not advertise alert quality when only an unrelated tab is available', async () => {
    unregisterTab();
    unregisterTab = addAlertRulesTab({ id: 'other-tab', text: 'Other tab', url: '/alerting/list/other' });
    render(<RuleListPage />);

    expect(await ui.groupedView.find()).toBeInTheDocument();
    expect(openButton.query()).not.toBeInTheDocument();
  });

  it('tracks clicks on the alert quality link', async () => {
    const { user } = render(<RuleListPage />);
    const link = await openButton.find();
    link.addEventListener('click', (event) => event.preventDefault());

    await user.click(link);

    expect(addEventSpy).toHaveBeenCalledWith({
      type: EchoEventType.Interaction,
      payload: expect.objectContaining({ interactionName: 'grafana_alerting_quality_banner_click' }),
    });
  });

  it('tracks and persists dismissal across page mounts', async () => {
    const { user, unmount } = render(<RuleListPage />);

    expect(await openButton.find()).toBeInTheDocument();
    await user.click(byRole('button', { name: 'Close alert' }).get(banner.get()));

    expect(addEventSpy).toHaveBeenCalledWith({
      type: EchoEventType.Interaction,
      payload: expect.objectContaining({ interactionName: 'grafana_alerting_quality_banner_dismiss' }),
    });
    expect(localStorage.getItem(dismissedKey)).toBe('true');
    expect(banner.query()).not.toBeInTheDocument();
    unmount();
    render(<RuleListPage />);

    expect(await ui.groupedView.find()).toBeInTheDocument();
    expect(openButton.query()).not.toBeInTheDocument();
  });

  it('does not share dismissal between organizations', async () => {
    localStorage.setItem(otherOrgDismissedKey, 'true');
    render(<RuleListPage />);

    expect(await openButton.find()).toBeInTheDocument();
  });
});

describe('RuleListPage v2', () => {
  it('should show grouped view by default', async () => {
    render(<RuleListPage />);

    // Wait for the lazy-loaded RulesFilterV2 (Suspense) to settle before asserting
    await waitFor(() => expect(ui.searchInput.get()).toBeInTheDocument());
    expect(await ui.groupedView.find()).toBeInTheDocument();
    expect(ui.filterView.query()).not.toBeInTheDocument();
  });

  it('should show grouped view when invalid view parameter is provided', async () => {
    render(<RuleListPage />, {
      historyOptions: {
        initialEntries: ['/?view=invalid'],
      },
    });

    expect(await ui.groupedView.find()).toBeInTheDocument();
    expect(ui.filterView.query()).not.toBeInTheDocument();
  });

  it('should show list view when "view=list" URL parameter is present', async () => {
    render(<RuleListPage />, { historyOptions: { initialEntries: ['/?view=list'] } });

    expect(await ui.filterView.find()).toBeInTheDocument();
    expect(ui.groupedView.query()).not.toBeInTheDocument();
  });

  it('should show grouped view when only group filter is applied', async () => {
    render(<RuleListPage />, { historyOptions: { initialEntries: ['/?search=group:cpu-usage'] } });

    expect(await ui.groupedView.find()).toBeInTheDocument();
    expect(ui.filterView.query()).not.toBeInTheDocument();
  });

  it('should show grouped view when only namespace filter is applied', async () => {
    render(<RuleListPage />, { historyOptions: { initialEntries: ['/?search=namespace:global'] } });

    expect(await ui.groupedView.find()).toBeInTheDocument();
    expect(ui.filterView.query()).not.toBeInTheDocument();
  });

  it('should show grouped view when both group and namespace filters are applied', async () => {
    render(<RuleListPage />, { historyOptions: { initialEntries: ['/?search=group:cpu-usage namespace:global'] } });

    expect(await ui.groupedView.find()).toBeInTheDocument();
    expect(ui.filterView.query()).not.toBeInTheDocument();
  });

  it('should show list view when group and namespace filters are combined with other filter types', async () => {
    render(<RuleListPage />, {
      historyOptions: { initialEntries: ['/?search=group:cpu-usage namespace:global state:firing'] },
    });

    expect(await ui.filterView.find()).toBeInTheDocument();
    expect(ui.groupedView.query()).not.toBeInTheDocument();
  });

  it('should show grouped view when view parameter is empty', async () => {
    render(<RuleListPage />, { historyOptions: { initialEntries: ['/?view='] } });

    expect(await ui.groupedView.find()).toBeInTheDocument();
    expect(ui.filterView.query()).not.toBeInTheDocument();
  });

  it('should show grouped view when search parameter is empty', async () => {
    render(<RuleListPage />, { historyOptions: { initialEntries: ['/?search='] } });

    expect(await ui.groupedView.find()).toBeInTheDocument();
    expect(ui.filterView.query()).not.toBeInTheDocument();
  });

  it.each<{ filterType: keyof RulesFilter; searchQuery: string }>([
    { filterType: 'freeFormWords', searchQuery: 'cpu alert' },
    { filterType: 'ruleName', searchQuery: 'rule:"cpu 80%"' },
    { filterType: 'ruleState', searchQuery: 'state:firing' },
    { filterType: 'ruleType', searchQuery: 'type:alerting' },
    { filterType: 'dataSourceNames', searchQuery: 'datasource:prometheus' },
    { filterType: 'labels', searchQuery: 'label:team=backend' },
    { filterType: 'ruleHealth', searchQuery: 'health:error' },
    { filterType: 'contactPoint', searchQuery: 'contactPoint:slack' },
  ])('should show list view when %s filter is applied', async ({ filterType, searchQuery }) => {
    render(<RuleListPage />, { historyOptions: { initialEntries: [`/?search=${encodeURIComponent(searchQuery)}`] } });

    expect(await ui.filterView.find()).toBeInTheDocument();
    expect(ui.groupedView.query()).not.toBeInTheDocument();
  });

  it('should show list view when "view=list" URL parameter is present with group filter', async () => {
    render(<RuleListPage />, { historyOptions: { initialEntries: ['/?view=list&search=group:cpu-usage'] } });

    expect(await ui.filterView.find()).toBeInTheDocument();
    expect(ui.groupedView.query()).not.toBeInTheDocument();
  });

  it('should show list view when "view=list" URL parameter is present with namespace filter', async () => {
    render(<RuleListPage />, { historyOptions: { initialEntries: ['/?view=list&search=namespace:global'] } });

    expect(await ui.filterView.find()).toBeInTheDocument();
    expect(ui.groupedView.query()).not.toBeInTheDocument();
  });

  it('should show list view when "view=list" URL parameter is present with both group and namespace filters', async () => {
    render(<RuleListPage />, {
      historyOptions: { initialEntries: ['/?view=list&search=group:cpu-usage namespace:global'] },
    });

    expect(await ui.filterView.find()).toBeInTheDocument();
    expect(ui.groupedView.query()).not.toBeInTheDocument();
  });
});

describe('RuleListPage v2 namespace suggestions', () => {
  const externalRequests: string[] = [];

  beforeEach(() => {
    setupDataSources();
    mockComboboxRect();
    grantUserPermissions([AccessControlAction.AlertingRuleExternalRead]);
    externalRequests.length = 0;
    for (const [uid, name] of [
      ['mimir-a', 'Mimir A'],
      ['mimir-b', 'Mimir B'],
    ]) {
      alertingFactory.dataSource.build({ uid, name, jsonData: { manageAlerts: true } });
    }
    setGrafanaPromRules([alertingFactory.prometheus.grafana.group.build({ file: 'Grafana folder', rules: [] })]);
    server.use(
      http.get('/api/prometheus/:uid/api/v1/rules', ({ params }) => {
        if (params.uid === 'grafana') {
          return;
        }
        const uid = String(params.uid);
        externalRequests.push(uid);
        return HttpResponse.json({
          status: 'success',
          data: {
            groups: ['shared-namespace', `${uid}-namespace`].map((file) =>
              alertingFactory.prometheus.group.build({ file, rules: [] })
            ),
          },
        });
      })
    );
  });

  afterEach(async () => {
    await act(async () => {
      setupDataSources(...initialDataSources);
    });
  });

  it('only requests and suggests namespaces from the selected source, including after selection changes', async () => {
    const search = 'datasource:"Mimir A"';
    const { user } = render(<RuleListPage />, {
      historyOptions: { initialEntries: [`/alerting/list?view=list&search=${encodeURIComponent(search)}`] },
    });

    await user.click(await screen.findByPlaceholderText('Select namespace'));

    expect(await screen.findByRole('option', { name: 'mimir-a-namespace Mimir A' })).toBeVisible();
    expect(externalRequests).toEqual(['mimir-a']);
    expect(screen.queryByRole('option', { name: /mimir-b-namespace/ })).not.toBeInTheDocument();
    expect(screen.getByRole('option', { name: 'shared-namespace Mimir A' })).toBeVisible();
    expect(screen.getByRole('option', { name: 'Grafana folder Grafana folder' })).toBeVisible();

    await user.clear(ui.searchInput.get());
    await user.type(ui.searchInput.get(), 'datasource:"Mimir B"{Enter}');
    await user.click(await screen.findByPlaceholderText('Select namespace'));

    expect(await screen.findByRole('option', { name: 'mimir-b-namespace Mimir B' })).toBeVisible();
    expect(externalRequests).toEqual(['mimir-a', 'mimir-b']);
    expect(screen.queryByRole('option', { name: /mimir-a-namespace/ })).not.toBeInTheDocument();
    expect(screen.getByRole('option', { name: 'shared-namespace Mimir B' })).toBeVisible();
  });

  it.each([
    { selection: 'no data source selected', search: '' },
    { selection: 'multiple data sources selected', search: 'datasource:"Mimir A" datasource:"Mimir B"' },
  ])('searches both sources and deduplicates shared namespaces with $selection', async ({ search }) => {
    const { user } = render(<RuleListPage />, {
      historyOptions: { initialEntries: [`/alerting/list?view=list&search=${encodeURIComponent(search)}`] },
    });
    const namespaceInput = await screen.findByPlaceholderText('Select namespace');
    await user.click(namespaceInput);

    expect(await screen.findByRole('option', { name: 'shared-namespace Multiple data sources' })).toBeVisible();
    expect(screen.getByRole('option', { name: 'mimir-a-namespace Mimir A' })).toBeVisible();
    expect(screen.getByRole('option', { name: 'mimir-b-namespace Mimir B' })).toBeVisible();
    expect(externalRequests).toEqual(['mimir-a', 'mimir-b']);

    await user.type(namespaceInput, 'SHAred');

    await waitFor(() => expect(screen.getAllByRole('option')).toHaveLength(1));
    expect(screen.getByRole('option', { name: 'shared-namespace Multiple data sources' })).toBeVisible();
  });

  it('does not treat a data source UID as an explicitly selected name', async () => {
    const { user } = render(<RuleListPage />, {
      historyOptions: { initialEntries: ['/alerting/list?view=list&search=datasource:mimir-a'] },
    });

    await user.click(await screen.findByPlaceholderText('Select namespace'));

    expect(await screen.findByRole('option', { name: 'Grafana folder Grafana folder' })).toBeVisible();
    expect(screen.getAllByRole('option')).toHaveLength(1);
    expect(externalRequests).toEqual([]);
  });
});

describe('RuleListActions', () => {
  const ui = {
    newRuleButton: byRole('link', { name: /^new alert rule$/i }),
    moreButton: byRole('button', { name: /more/i }),
    moreMenu: byRole('menu'),
    menuOptions: {
      newAlertRuleForExport: byRole('menuitem', { name: /new alert rule for export/i }),
      newGrafanaRecordingRule: byRole('menuitem', { name: /new grafana recording rule/i }),
      newDataSourceRecordingRule: byRole('menuitem', { name: /new data source recording rule/i }),
      importAlertRules: byRole('menuitem', { name: /import alert rules/i }),
      exportAllGrafanaRules: byRole('menuitem', { name: /export all grafana rules/i }),
    },
    exportDrawer: byRole('dialog', { name: /export/i }),
  };

  beforeEach(() => {
    jest.clearAllMocks();
    // Default to Viewer role (non-admin)
    grantUserRole(OrgRole.Viewer);
  });

  it.each([
    { permissions: [AccessControlAction.AlertingRuleCreate] },
    { permissions: [AccessControlAction.AlertingRuleExternalWrite] },
    { permissions: [AccessControlAction.AlertingRuleCreate, AccessControlAction.AlertingRuleExternalWrite] },
  ])('should show "New alert rule" button when the user has $permissions permissions', async ({ permissions }) => {
    grantUserPermissions(permissions);

    render(<RuleListActions />);

    expect(await ui.newRuleButton.find()).toBeInTheDocument();
    expect(ui.moreButton.get()).toBeInTheDocument();
  });

  it('should not show "New alert rule" button when user has no permissions to create rules', async () => {
    grantUserPermissions([]);

    render(<RuleListActions />);

    expect(await ui.moreButton.find()).toBeInTheDocument();
    expect(ui.newRuleButton.query()).not.toBeInTheDocument();
  });

  it('should only show New alert rule for export when the user has view Grafana rules permission', async () => {
    grantUserPermissions([AccessControlAction.AlertingRuleRead]);

    const { user } = render(<RuleListActions />);

    await user.click(ui.moreButton.get());
    const menu = await ui.moreMenu.find();

    expect(ui.newRuleButton.query()).not.toBeInTheDocument();
    expect(ui.menuOptions.newAlertRuleForExport.query(menu)).toBeInTheDocument();
    expect(ui.menuOptions.newGrafanaRecordingRule.query(menu)).not.toBeInTheDocument();
    expect(ui.menuOptions.newDataSourceRecordingRule.query(menu)).not.toBeInTheDocument();
  });

  it('should show "New Grafana recording rule" option when user has Grafana rule permissions', async () => {
    grantUserPermissions([AccessControlAction.AlertingRuleCreate]);

    const { user } = render(<RuleListActions />);

    await user.click(ui.moreButton.get());
    const menu = await ui.moreMenu.find();

    expect(ui.menuOptions.newAlertRuleForExport.query(menu)).toBeInTheDocument();
    expect(ui.menuOptions.newGrafanaRecordingRule.query(menu)).toBeInTheDocument();
    expect(ui.menuOptions.newDataSourceRecordingRule.query(menu)).not.toBeInTheDocument();
  });

  it('should show "New Data source recording rule" option when user has external rule permissions', async () => {
    grantUserPermissions([AccessControlAction.AlertingRuleExternalWrite]);

    const { user } = render(<RuleListActions />);

    await user.click(ui.moreButton.get());
    const menu = await ui.moreMenu.find();

    expect(ui.menuOptions.newAlertRuleForExport.query(menu)).toBeInTheDocument();
    expect(ui.menuOptions.newGrafanaRecordingRule.query(menu)).not.toBeInTheDocument();
    expect(ui.menuOptions.newDataSourceRecordingRule.query(menu)).toBeInTheDocument();
  });

  it('should show both recording rule options when user has all permissions', async () => {
    grantUserPermissions([AccessControlAction.AlertingRuleCreate, AccessControlAction.AlertingRuleExternalWrite]);

    const { user } = render(<RuleListActions />);

    await user.click(ui.moreButton.get());
    const menu = await ui.moreMenu.find();

    expect(ui.menuOptions.newAlertRuleForExport.query(menu)).toBeInTheDocument();
    expect(ui.menuOptions.newGrafanaRecordingRule.query(menu)).toBeInTheDocument();
    expect(ui.menuOptions.newDataSourceRecordingRule.query(menu)).toBeInTheDocument();
  });

  describe('Import rules', () => {
    it('should show "Import alert rules" option when user has required permissions', async () => {
      grantUserPermissions([
        AccessControlAction.AlertingRuleRead,
        AccessControlAction.AlertingRuleCreate,
        AccessControlAction.AlertingProvisioningSetStatus,
      ]);

      const { user } = render(<RuleListActions />);

      await user.click(ui.moreButton.get());
      const menu = await ui.moreMenu.find();

      expect(ui.menuOptions.importAlertRules.query(menu)).toBeInTheDocument();
    });

    it('should not show "Import alert rules" option when user lacks required permissions', async () => {
      // Keep default Viewer role and only read permissions
      grantUserPermissions([AccessControlAction.AlertingRuleRead]);

      const { user } = render(<RuleListActions />);

      await user.click(ui.moreButton.get());
      const menu = await ui.moreMenu.find();

      expect(ui.menuOptions.importAlertRules.query(menu)).not.toBeInTheDocument();
    });

    it('should have correct URL for "Import alert rules" menu item', async () => {
      grantUserPermissions([
        AccessControlAction.AlertingRuleRead,
        AccessControlAction.AlertingRuleCreate,
        AccessControlAction.AlertingProvisioningSetStatus,
      ]);

      const { user } = render(<RuleListActions />);

      await user.click(ui.moreButton.get());
      const menu = await ui.moreMenu.find();
      const importMenuItem = ui.menuOptions.importAlertRules.get(menu);

      expect(importMenuItem).toHaveAttribute('href', '/alerting/import-datasource-managed-rules');
    });
  });

  describe('Import wizard flag on', () => {
    // The reset fires OpenFeature events while components are still mounted, so it needs act.
    afterEach(async () => {
      await act(async () => {
        setTestFlags();
      });
    });

    // The route sends admins on to the Settings > Import tab, so the item has one URL for everyone.
    it.each([OrgRole.Admin, OrgRole.Editor])(
      'links %s users with both permissions to the import route',
      async (role) => {
        setTestFlags(IMPORT_WIZARD_FLAGS);
        grantUserRole(role);
        grantUserPermissions([
          AccessControlAction.AlertingRuleCreate,
          AccessControlAction.AlertingProvisioningSetStatus,
        ]);

        const { user } = render(<RuleListActions />);
        await user.click(ui.moreButton.get());
        const menu = await ui.moreMenu.find();

        expect(ui.menuOptions.importAlertRules.get(menu)).toHaveAttribute(
          'href',
          '/alerting/import-datasource-managed-rules'
        );
      }
    );

    it('does not offer rule import with only one of the two permissions', async () => {
      setTestFlags(IMPORT_WIZARD_FLAGS);
      grantUserRole(OrgRole.Editor);
      grantUserPermissions([AccessControlAction.AlertingRuleCreate]);

      const { user } = render(<RuleListActions />);
      await user.click(ui.moreButton.get());
      const menu = await ui.moreMenu.find();

      expect(ui.menuOptions.importAlertRules.query(menu)).not.toBeInTheDocument();
    });
  });

  describe('Export All Grafana Rules', () => {
    it('should show "Export all Grafana rules" option when user has export permissions', async () => {
      grantUserPermissions([AccessControlAction.AlertingRuleRead]);

      const { user } = render(<RuleListActions />);

      await user.click(ui.moreButton.get());
      const menu = await ui.moreMenu.find();

      expect(ui.menuOptions.exportAllGrafanaRules.query(menu)).toBeInTheDocument();
    });

    it('should not show "Export all Grafana rules" option when user lacks export permissions', async () => {
      grantUserPermissions([]); // No permissions

      const { user } = render(<RuleListActions />);

      await user.click(ui.moreButton.get());
      const menu = await ui.moreMenu.find();

      expect(ui.menuOptions.exportAllGrafanaRules.query(menu)).not.toBeInTheDocument();
    });

    it('should open export drawer when "Export all Grafana rules" is clicked', async () => {
      // Set up MSW mock for export endpoint
      setGrafanaRuleGroupExportResolver(() => {
        return HttpResponse.text('# Mock YAML export content\ngroups: []');
      });

      grantUserPermissions([AccessControlAction.AlertingRuleRead]);

      const { user } = render(<RuleListActions />);

      await user.click(ui.moreButton.get());
      const menu = await ui.moreMenu.find();
      const exportMenuItem = ui.menuOptions.exportAllGrafanaRules.get(menu);

      await user.click(exportMenuItem);

      expect(ui.exportDrawer.query()).toBeInTheDocument();
    });
  });

  describe('Data source options visibility', () => {
    it('should not show "New Data source recording rule" option when no data sources have manageAlerts enabled', async () => {
      // Set up only data sources with manageAlerts explicitly set to false
      // This replaces the default data sources that have manageAlerts defaulting to true
      setupDataSources(
        mockDataSource({
          name: 'Prometheus-disabled',
          uid: 'prometheus-disabled',
          type: 'prometheus',
          jsonData: { manageAlerts: false },
        })
      );

      grantUserPermissions([AccessControlAction.AlertingRuleExternalWrite]);

      const { user } = render(<RuleListActions />);

      await user.click(ui.moreButton.get());
      const menu = await ui.moreMenu.find();

      expect(ui.menuOptions.newDataSourceRecordingRule.query(menu)).not.toBeInTheDocument();
    });

    it('should show "New Data source recording rule" option when data sources have manageAlerts enabled', async () => {
      // Set up data source with manageAlerts enabled
      setupDataSources(
        mockDataSource({
          name: 'Prometheus-enabled',
          uid: 'prometheus-enabled',
          type: 'prometheus',
          jsonData: { manageAlerts: true },
        })
      );

      grantUserPermissions([AccessControlAction.AlertingRuleExternalWrite]);

      const { user } = render(<RuleListActions />);

      await user.click(ui.moreButton.get());
      const menu = await ui.moreMenu.find();

      expect(ui.menuOptions.newDataSourceRecordingRule.query(menu)).toBeInTheDocument();
    });
  });
});

describe('RuleListPage v2 - View switching', () => {
  it('should preserve both group and namespace filters when switching from list view to grouped view', async () => {
    // Start with list view and both group and namespace filters
    const { user } = render(<RuleListPage />, {
      historyOptions: { initialEntries: ['/?view=list&search=group:cpu-usage namespace:global'] },
    });
    expect(await ui.filterView.find()).toBeInTheDocument();

    // Click the "Grouped" view button
    const groupedButton = await ui.modeSelector.grouped.find();
    await user.click(groupedButton);

    // Should preserve both filters and switch to grouped view
    expect(await ui.groupedView.find()).toBeInTheDocument();
    expect(ui.filterView.query()).not.toBeInTheDocument();

    // Verify filters are preserved
    expect(ui.searchInput.get()).toHaveValue('group:cpu-usage namespace:global');
    expect(ui.modeSelector.list.query()).not.toBeChecked();
  });

  it('should clear all filters when switching from list view to grouped view with group, namespace and other filters', async () => {
    // Start with list view with all types of filters
    const { user } = render(<RuleListPage />, {
      historyOptions: {
        initialEntries: ['/?view=list&search=group:cpu-usage namespace:global state:firing rule:"test"'],
      },
    });
    expect(await ui.filterView.find()).toBeInTheDocument();

    // Click the "Grouped" view button
    const groupedButton = await ui.modeSelector.grouped.find();
    await user.click(groupedButton);

    // Should clear all filters because other filters are present
    expect(await ui.groupedView.find()).toBeInTheDocument();
    expect(ui.filterView.query()).not.toBeInTheDocument();

    // Verify all filters are cleared
    expect(ui.searchInput.get()).toHaveValue('');
    expect(ui.modeSelector.list.query()).not.toBeChecked();
  });
});
describe('RuleListPage v2 - Default search auto-apply', () => {
  // These tests verify that the default search is applied at the page level,
  // BEFORE child components mount, preventing double API requests.

  testWithFeatureToggles({ enable: ['alertingListViewV2'] });

  beforeEach(() => {
    // Clear the visited flag so the hook detects this as a first visit
    sessionStorage.removeItem('grafana.alerting.ruleList.visited');
    // Clear mock call history between tests
    loadDefaultSavedSearchMock.mockClear();
  });

  it('should apply default search before rendering child components', async () => {
    const mockDefaultSearch = {
      id: '1',
      name: 'My Default',
      query: 'state:firing',
      isDefault: true,
      createdAt: Date.now(),
    };

    // Mock loadDefaultSavedSearch to return a default search
    loadDefaultSavedSearchMock.mockResolvedValue(mockDefaultSearch);

    render(<RuleListPage />);

    // Wait for loadDefaultSavedSearch to be called
    await waitFor(() => {
      expect(loadDefaultSavedSearchMock).toHaveBeenCalled();
    });

    // Wait for the filter view to render with the applied search
    await waitFor(() => {
      expect(ui.filterView.get()).toBeInTheDocument();
    });

    // Verify the search input shows the applied search query
    expect(ui.searchInput.get()).toHaveValue('state:firing');
  });

  it('should not apply default search when URL already has search parameter', async () => {
    const mockDefaultSearch = {
      id: '1',
      name: 'My Default',
      query: 'state:firing',
      isDefault: true,
      createdAt: Date.now(),
    };

    // loadDefaultSavedSearch should not be called when URL has search param
    loadDefaultSavedSearchMock.mockResolvedValue(mockDefaultSearch);

    render(<RuleListPage />, {
      historyOptions: { initialEntries: ['/?search=label:team=backend'] },
    });

    // Wait for the component to render
    await waitFor(() => {
      expect(ui.searchInput.get()).toBeInTheDocument();
    });

    // Should show the URL's search, not the default
    expect(ui.searchInput.get()).toHaveValue('label:team=backend');

    // Verify loadDefaultSavedSearch was not called because filters are already active
    // The hook should not execute at all when hasActiveFilters is true
    expect(loadDefaultSavedSearchMock).not.toHaveBeenCalled();
  });

  it('should render normally when no default search exists', async () => {
    loadDefaultSavedSearchMock.mockResolvedValue(null);

    render(<RuleListPage />);

    // Wait for the component to render after checking for default search
    await waitFor(() => {
      expect(ui.groupedView.get()).toBeInTheDocument();
    });

    expect(ui.searchInput.get()).toHaveValue('');
  });
});

describe('RuleListActions with the Prometheus Alerting plugin', () => {
  setupPrometheusAlertingPlugin();

  const ui = {
    newRuleButton: byRole('link', { name: /^new alert rule$/i }),
    moreButton: byRole('button', { name: /more/i }),
    moreMenu: byRole('menu'),
    menuOptions: {
      newGrafanaRecordingRule: byRole('menuitem', { name: /new grafana recording rule/i }),
      newDataSourceRecordingRule: byRole('menuitem', { name: /new data source recording rule/i }),
    },
  };

  beforeEach(() => {
    jest.clearAllMocks();
    grantUserRole(OrgRole.Viewer);
    setupDataSources(
      mockDataSource({
        name: 'Prometheus-enabled',
        uid: 'prometheus-enabled',
        type: 'prometheus',
        jsonData: { manageAlerts: true },
      })
    );
  });

  it('stops offering to create a data source recording rule', async () => {
    grantUserPermissions([AccessControlAction.AlertingRuleCreate, AccessControlAction.AlertingRuleExternalWrite]);

    const { user } = render(<RuleListActions />);

    await user.click(await ui.moreButton.find());
    const menu = await ui.moreMenu.find();

    expect(ui.menuOptions.newGrafanaRecordingRule.query(menu)).toBeInTheDocument();
    expect(ui.menuOptions.newDataSourceRecordingRule.query(menu)).not.toBeInTheDocument();
  });

  it('hides "New alert rule" from someone who could only ever create a data source managed one', async () => {
    grantUserPermissions([AccessControlAction.AlertingRuleExternalWrite]);

    render(<RuleListActions />);

    expect(await ui.moreButton.find()).toBeInTheDocument();
    // The plugin check settles a render after the actions first appear, so the button is briefly
    // there before it goes.
    await waitFor(() => expect(ui.newRuleButton.query()).not.toBeInTheDocument());
  });

  it('still offers "New alert rule" to someone who can create Grafana managed rules', async () => {
    grantUserPermissions([AccessControlAction.AlertingRuleCreate]);

    render(<RuleListActions />);

    expect(await ui.newRuleButton.find()).toBeInTheDocument();
  });
});
