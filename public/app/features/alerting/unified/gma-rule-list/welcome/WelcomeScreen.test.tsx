import { act, render, userEvent } from 'test/test-utils';
import { byRole } from 'testing-library-selector';

import { reportInteraction } from '@grafana/runtime';
import { FlagKeys, UserStorage } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { getSplashScreenConfig } from 'app/core/components/SplashScreenModal/splashContent';
import { AccessControlAction } from 'app/types/accessControl';

import { setupMswServer } from '../../mockApi';
import { grantUserPermissions, mockDataSource } from '../../mocks';
import { setupDataSources } from '../../testSetup/datasources';
import { DataSourceType } from '../../utils/datasource';

import { WelcomeScreen } from './WelcomeScreen';

jest.mock('@grafana/runtime', () => {
  const actual = jest.requireActual('@grafana/runtime');
  return Object.defineProperty({ ...actual, reportInteraction: jest.fn() }, 'locationService', {
    enumerable: true,
    get: () => actual.locationService,
  });
});

const reportInteractionMock = jest.mocked(reportInteraction);

setupMswServer();

const ui = {
  dialog: byRole('dialog', { name: "What's new in the alert rule list" }),
  title: byRole('heading', { level: 2 }),
  close: byRole('button', { name: 'Close' }),
  getStarted: byRole('button', { name: 'Get started' }),
  readWhatsNew: byRole('link', { name: /Read what's new/ }),
  importRules: byRole('link', { name: 'Import to Grafana' }),
  installPlugin: byRole('link', { name: 'Install the plugin' }),
  slideCounter: byRole('tab'),
  lastSlide: (n: number) => byRole('tab', { name: `Go to slide ${n}` }),
};

function setupExternalRulesSource() {
  setupDataSources(
    mockDataSource({
      name: 'prometheus',
      uid: 'prometheus-uid',
      type: DataSourceType.Prometheus,
      jsonData: { manageAlerts: true },
    })
  );
}

async function slideTitles() {
  const titles = [];
  for (const tab of await ui.slideCounter.findAll()) {
    await userEvent.click(tab);
    titles.push(ui.title.get().textContent);
  }
  return titles;
}

beforeEach(() => {
  localStorage.clear();
  reportInteractionMock.mockClear();
  grantUserPermissions([
    AccessControlAction.AlertingRuleCreate,
    AccessControlAction.AlertingProvisioningSetStatus,
    AccessControlAction.AlertingRuleExternalRead,
  ]);
  setupDataSources();
});

describe('WelcomeScreen', () => {
  it('walks through an intro and the four changes when there are no data source rule sources', async () => {
    render(<WelcomeScreen />);

    expect(await ui.dialog.find()).toBeInTheDocument();
    expect(await slideTitles()).toEqual([
      'Meet the new alert rule list',
      'Evaluation groups are gone',
      'Browse your rules by folder',
      'One page each for alert rules and recording rules',
      'Rule sequences',
      'Your saved searches carry over',
    ]);
    expect(ui.importRules.query()).not.toBeInTheDocument();
  });

  it('follows the intro with a slide about data source-managed rules, with import and install buttons, when external rule sources exist', async () => {
    grantUserPermissions([
      AccessControlAction.AlertingRuleCreate,
      AccessControlAction.AlertingProvisioningSetStatus,
      AccessControlAction.AlertingRuleExternalRead,
      AccessControlAction.PluginsInstall,
    ]);
    setupExternalRulesSource();
    render(<WelcomeScreen />);

    await userEvent.click(await ui.lastSlide(2).find());

    expect(ui.title.get()).toHaveTextContent('Data source-managed rules are no longer supported');
    expect(ui.importRules.get()).toHaveAttribute('href', '/alerting/import-datasource-managed-rules');
    expect(ui.installPlugin.get()).toHaveAttribute('href', '/plugins/grafana-prometheusalerting-app');
  });

  it('offers no plugin install to users who cannot install plugins', async () => {
    setupExternalRulesSource();
    render(<WelcomeScreen />);

    await userEvent.click(await ui.lastSlide(2).find());

    expect(ui.importRules.get()).toBeInTheDocument();
    expect(ui.installPlugin.query()).not.toBeInTheDocument();
  });

  it('links the rule sequences slide to the rule sequences docs', async () => {
    render(<WelcomeScreen />);

    await userEvent.click(await ui.lastSlide(5).find());

    expect(ui.title.get()).toHaveTextContent('Rule sequences');
    expect(byRole('link', { name: /Read the docs/ }).get()).toHaveAttribute(
      'href',
      'https://grafana.com/docs/grafana/latest/alerting/alerting-rules/rule-sequences/'
    );
    expect(ui.readWhatsNew.query()).not.toBeInTheDocument();
  });

  it('closes on Get started and stays closed on the next visit', async () => {
    const { unmount } = render(<WelcomeScreen />);

    await userEvent.click(await ui.getStarted.find());

    expect(ui.dialog.query()).not.toBeInTheDocument();
    expect(reportInteractionMock).toHaveBeenCalledWith('grafana_alerting_gma_welcome_button_clicked', {
      button: 'get_started',
      slide: 'intro',
    });

    unmount();
    render(<WelcomeScreen />);
    await act(() => Promise.resolve());
    expect(ui.dialog.query()).not.toBeInTheDocument();
  });

  it('reports the slide it was closed on', async () => {
    render(<WelcomeScreen />);

    await userEvent.click(await ui.lastSlide(2).find());
    await userEvent.click(ui.close.get());

    expect(ui.dialog.query()).not.toBeInTheDocument();
    expect(reportInteractionMock).toHaveBeenCalledWith('grafana_alerting_gma_welcome_dismissed', {
      slide: 'intervals',
    });
  });

  it("stays open after Read what's new, but not on the next visit", async () => {
    const { unmount } = render(<WelcomeScreen />);

    const link = await ui.readWhatsNew.find();
    expect(link).toHaveAttribute('target', '_blank');
    await userEvent.click(link);

    expect(ui.dialog.get()).toBeInTheDocument();
    expect(reportInteractionMock).toHaveBeenCalledWith('grafana_alerting_gma_welcome_button_clicked', {
      button: 'read_whats_new',
      slide: 'intro',
    });

    unmount();
    render(<WelcomeScreen />);
    await act(() => Promise.resolve());
    expect(ui.dialog.query()).not.toBeInTheDocument();
  });

  describe("with Grafana's splash screen enabled", () => {
    beforeEach(() => setTestFlags({ [FlagKeys.SplashScreen]: true }));
    afterEach(async () => {
      await act(async () => {
        setTestFlags();
      });
    });

    it('waits while the splash screen is showing', async () => {
      render(<WelcomeScreen />);
      await act(() => Promise.resolve());

      expect(ui.dialog.query()).not.toBeInTheDocument();
    });

    it('shows once the current splash screen was dismissed', async () => {
      await new UserStorage('grafana-splash-screen').setItem('dismissedVersion', getSplashScreenConfig().version);
      render(<WelcomeScreen />);

      expect(await ui.dialog.find()).toBeInTheDocument();
    });
  });
});
