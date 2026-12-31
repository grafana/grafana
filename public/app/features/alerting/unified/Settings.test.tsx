import { screen, waitFor, within } from '@testing-library/react';
import { render } from 'test/test-utils';
import { byRole, byTestId, byText } from 'testing-library-selector';

import { type AlertManagerDataSourceJsonData } from '@grafana/alerting/internal';

import SettingsPage from './Settings';
import DataSourcesResponse from './components/settings/mocks/api/datasources.json';
import { setupGrafanaManagedServer, withExternalOnlySetting } from './components/settings/mocks/server';
import { setupMswServer } from './mockApi';
import { grantUserRole, mockDataSource } from './mocks';
import { addSettingsSection } from './settings/extensions';
import { setupDataSources } from './testSetup/datasources';
import { setupPrometheusAlertingPlugin } from './testSetup/prometheusAlertingPlugin';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  useReturnToPrevious: jest.fn(),
}));

const server = setupMswServer();

// The cards come from /api/datasources, and their types come from the data source list. Seed both with the same
// data sources, as in a running Grafana.
function setupAlertmanagerDataSources() {
  setupDataSources(
    ...DataSourcesResponse.map(({ uid, name, type, jsonData, readOnly }) =>
      // The fixture is untyped JSON, so `implementation` is a plain string.
      mockDataSource({ uid, name, type, jsonData: jsonData as AlertManagerDataSourceJsonData, readOnly })
    )
  );
}

const ui = {
  builtInAlertmanagerSection: byText('Built-in Alertmanager'),
  otherAlertmanagerSection: byText('Other Alertmanagers'),

  alertmanagerCard: (name: string) => byTestId(`alertmanager-card-${name}`),
  builtInAlertmanagerCard: byTestId('alertmanager-card-Grafana built-in'),

  statusReceiving: byText(/receiving grafana-managed alerts/i),
  statusNotReceiving: byText(/not receiving/i),

  configurationDrawer: byRole('dialog', { name: 'Grafana built-in Alertmanager' }),
  editConfigurationButton: byRole('button', { name: /edit configuration/i }),
  viewConfigurationButton: byRole('button', { name: /view configuration/i }),
  saveConfigurationButton: byRole('button', { name: /save/i }),

  enableButton: byRole('button', { name: 'Enable' }),
  disableButton: byRole('button', { name: 'Disable' }),

  versionsTab: byRole('tab', { name: /versions/i }),
  provisionedBadge: byText(/^Provisioned$/),

  // New selectors for extension tabs
  alertmanagerTab: byRole('tab', { name: 'Alertmanagers' }),
  enrichmentTab: byRole('tab', { name: 'Enrichment' }),
  notificationsTab: byRole('tab', { name: 'Notifications' }),
  customTab: (name: string) => byRole('tab', { name }),
};

describe('Alerting settings', () => {
  const unregisterSections: Array<() => void> = [];

  function registerSettingsSection(section: Parameters<typeof addSettingsSection>[0]) {
    unregisterSections.push(addSettingsSection(section));
  }

  beforeEach(() => {
    grantUserRole('ServerAdmin');
    setupGrafanaManagedServer(server);
    setupAlertmanagerDataSources();
  });

  afterEach(() => {
    unregisterSections.splice(0).forEach((unregisterSection) => unregisterSection());
  });

  it('should render the page with Built-in only enabled, others disabled', async () => {
    render(<SettingsPage />);

    expect(await ui.builtInAlertmanagerSection.find()).toBeInTheDocument();
    expect(ui.otherAlertmanagerSection.get()).toBeInTheDocument();

    // check internal alertmanager configuration
    expect(ui.builtInAlertmanagerCard.get()).toBeInTheDocument();

    expect(ui.statusReceiving.get(ui.builtInAlertmanagerCard.get())).toBeInTheDocument();

    // check external alertmanagers
    DataSourcesResponse.forEach((ds) => {
      // get the card for datasource
      const card = ui.alertmanagerCard(ds.name).get();

      // expect link to data source, provisioned badge, type, and status
      expect(within(card).getByRole('link', { name: ds.name })).toBeInTheDocument();
    });
  });

  it('should render the page with external only', async () => {
    render(<SettingsPage />);
    withExternalOnlySetting(server);

    await waitFor(() => {
      expect(ui.statusReceiving.query()).not.toBeInTheDocument();
    });
  });

  it('should be able to view configuration', async () => {
    const { user } = render(<SettingsPage />);

    // wait for loading to be done
    await waitFor(() => expect(ui.builtInAlertmanagerSection.get()).toBeInTheDocument());

    // open configuration drawer
    const internalAMCard = ui.builtInAlertmanagerCard.get();
    await user.click(ui.viewConfigurationButton.get(internalAMCard));
    expect(await ui.configurationDrawer.find()).toBeInTheDocument();

    expect(ui.saveConfigurationButton.query()).not.toBeInTheDocument();
  });

  it('should compare a previous configuration with the latest version', async () => {
    const { user } = render(<SettingsPage />);

    // wait for loading to be done
    expect(await ui.builtInAlertmanagerSection.find()).toBeInTheDocument();

    // open configuration drawer
    const internalAMCard = ui.builtInAlertmanagerCard.get();
    await user.click(ui.viewConfigurationButton.get(internalAMCard));
    expect(await ui.configurationDrawer.find()).toBeInTheDocument();

    // click versions tab
    await user.click(ui.versionsTab.get());

    expect(await screen.findByText(/last applied/i)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Compare' }));

    expect(await screen.findByRole('textbox', { name: 'Original' })).toHaveTextContent('previous template');
    expect(screen.getByRole('textbox', { name: 'Modified' })).toHaveTextContent('current template');
  });

  it('should correctly render provisioned data sources', async () => {
    render(<SettingsPage />);

    // wait for loading to be done
    await waitFor(() => expect(ui.builtInAlertmanagerSection.get()).toBeInTheDocument());

    // provisioned alertmanager card
    const provisionedCard = ui.alertmanagerCard('Provisioned Mimir-based Alertmanager').get();
    expect(ui.provisionedBadge.get(provisionedCard)).toBeInTheDocument();

    // should still be editable, once the async Alertmanager list knows its type
    expect(await ui.editConfigurationButton.find(provisionedCard)).toBeInTheDocument();

    // enable / disable should not be avaiable when provisioned
    const enableButton = ui.enableButton.query(provisionedCard);
    const disableButton = ui.disableButton.query(provisionedCard);

    expect(enableButton).not.toBeInTheDocument();
    expect(disableButton).not.toBeInTheDocument();
  });

  it('should display additional tabs when settings extensions are registered', async () => {
    registerSettingsSection({
      id: 'enrichment',
      text: 'Enrichment',
      url: '/alerting/admin/enrichment',
      icon: 'star',
    });

    registerSettingsSection({
      id: 'notifications',
      text: 'Notifications',
      url: '/alerting/admin/notifications',
      icon: 'bell',
    });

    render(<SettingsPage />, {
      historyOptions: {
        initialEntries: ['/alerting/admin/alertmanager'],
      },
    });

    // Wait for the page to load
    await waitFor(() => expect(ui.builtInAlertmanagerSection.get()).toBeInTheDocument());

    // Check that the extension tabs are visible
    expect(ui.enrichmentTab.get()).toBeInTheDocument();
    expect(ui.notificationsTab.get()).toBeInTheDocument();
  });

  it('should correctly show active state for extension tabs based on route', async () => {
    registerSettingsSection({
      id: 'enrichment',
      text: 'Enrichment',
      url: '/alerting/admin/enrichment',
      icon: 'star',
    });

    // Render with the extension route as active
    render(<SettingsPage />, {
      historyOptions: {
        initialEntries: ['/alerting/admin/enrichment'],
      },
    });

    // Wait for the page to load
    await waitFor(() => expect(ui.builtInAlertmanagerSection.get()).toBeInTheDocument());

    // Check that the extension tab is visible and active
    const enrichmentTab = ui.enrichmentTab.get();
    expect(enrichmentTab).toBeInTheDocument();
    expect(enrichmentTab).toHaveAttribute('aria-selected', 'true');

    // Check that the default alertmanager tab is not active
    const alertmanagerTab = ui.alertmanagerTab.get();
    expect(alertmanagerTab).toHaveAttribute('aria-selected', 'false');
  });

  it('should handle multiple extensions correctly', async () => {
    registerSettingsSection({
      id: 'enrichment',
      text: 'Enrichment',
      url: '/alerting/admin/enrichment',
      icon: 'star',
    });

    registerSettingsSection({
      id: 'notifications',
      text: 'Notifications',
      url: '/alerting/admin/notifications',
      icon: 'bell',
    });

    registerSettingsSection({
      id: 'custom-settings',
      text: 'Custom Settings',
      url: '/alerting/admin/custom',
      icon: 'cog',
    });

    render(<SettingsPage />, {
      historyOptions: {
        initialEntries: ['/alerting/admin/alertmanager'],
      },
    });

    // Wait for the page to load
    await waitFor(() => expect(ui.builtInAlertmanagerSection.get()).toBeInTheDocument());

    // Check that all tabs are visible
    expect(ui.alertmanagerTab.get()).toBeInTheDocument();
    expect(ui.enrichmentTab.get()).toBeInTheDocument();
    expect(ui.notificationsTab.get()).toBeInTheDocument();
    expect(ui.customTab('Custom Settings').get()).toBeInTheDocument();
  });

  it('should not show extension tabs when no extensions are registered', async () => {
    render(<SettingsPage />, {
      historyOptions: {
        initialEntries: ['/alerting/admin/alertmanager'],
      },
    });

    // Wait for the page to load
    await waitFor(() => expect(ui.builtInAlertmanagerSection.get()).toBeInTheDocument());

    // Check that only the default alertmanager tab is visible
    expect(ui.alertmanagerTab.get()).toBeInTheDocument();
    expect(ui.enrichmentTab.query()).not.toBeInTheDocument();
    expect(ui.notificationsTab.query()).not.toBeInTheDocument();
  });
});

describe('Alerting settings with the Prometheus Alerting plugin', () => {
  setupPrometheusAlertingPlugin();

  beforeEach(() => {
    grantUserRole('ServerAdmin');
    setupGrafanaManagedServer(server);
    setupAlertmanagerDataSources();
  });

  it('leaves external Alertmanager configuration to the plugin but keeps enable/disable', async () => {
    render(<SettingsPage />);

    expect(await ui.builtInAlertmanagerSection.find()).toBeInTheDocument();

    for (const ds of DataSourcesResponse) {
      const card = ui.alertmanagerCard(ds.name).get();

      await waitFor(() => {
        expect(ui.editConfigurationButton.query(card)).not.toBeInTheDocument();
      });
      expect(ui.viewConfigurationButton.query(card)).not.toBeInTheDocument();
    }

    // Whether Grafana delivers its own alerts to an external Alertmanager is still ours to decide,
    // so the delivery controls stay. (Provisioned data sources never had them.)
    expect(ui.enableButton.queryAll().length + ui.disableButton.queryAll().length).toBeGreaterThan(0);
  });

  it('keeps "View configuration" on the built-in Alertmanager', async () => {
    render(<SettingsPage />);

    const internalAMCard = await ui.builtInAlertmanagerCard.find();
    expect(await ui.viewConfigurationButton.find(internalAMCard)).toBeInTheDocument();
  });
});
