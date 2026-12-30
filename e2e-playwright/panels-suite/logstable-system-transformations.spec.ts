import { type Locator } from '@playwright/test';
import { readFile } from 'fs/promises';

import { test, expect } from '@grafana/plugin-e2e';

import { PanelEditActions } from '../dashboard-new-layouts/page-objects/EditActions';
import { openPanelMoreActions } from '../utils/panel-actions';

const DASHBOARD_UID = 'adhjhtt';

test.use({
  openFeature: { flags: { 'grafana.panelPluginTransformations': true } },
  viewport: { width: 2000, height: 1080 },
});

test.describe('Panels test: LogsTable - system transformations', { tag: ['@panels', '@logstable'] }, () => {
  test('A transformation can rename and hide label columns', async ({ page, gotoDashboardPage }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: new URLSearchParams({ viewPanel: '5' }) });

    // The panel option puts bytes first, and the rename must not change that.
    await expect(page.getByRole('columnheader')).toHaveText([/Response size/, /timestamp/]);
    await expect(page.getByRole('checkbox', { name: 'referer', exact: true }), 'referer is offered').toBeAttached();
    await expect(page.getByRole('checkbox', { name: 'cluster', exact: true }), 'cluster is hidden').toHaveCount(0);
  });

  test('The override editor knows the label columns', async ({ page, gotoDashboardPage }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: new URLSearchParams({ editPanel: '5' }) });

    // The editor shows "referer (not found)" when the panel data has no such field.
    await expect(page.getByRole('combobox', { name: 'Fields with name' })).toHaveValue('referer');
  });

  test('Labels are not extracted twice when a panel reads another logs table', async ({ page, gotoDashboardPage }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: new URLSearchParams({ viewPanel: '6' }) });

    await expect(page.getByRole('columnheader', { name: 'timestamp' })).toBeVisible();
    // A second extraction renames its columns, for example to "referer 1".
    await expect(page.getByRole('checkbox', { name: /^referer/ })).toHaveCount(1);
  });
});

test.describe('Panels test: LogsTable - system transformation lifecycle', { tag: ['@panels', '@logstable'] }, () => {
  const LIBRARY_PANEL_UID = `logstable-lib-${crypto.randomUUID().slice(0, 8)}`;
  let dashboardUid: string;

  test.beforeAll(async ({ request }) => {
    const libraryPanel = await request.post('/api/library-elements', {
      data: {
        uid: LIBRARY_PANEL_UID,
        name: LIBRARY_PANEL_UID,
        kind: 1,
        model: logsPanel({ id: 3, title: 'Library logs', variable: 'source', y: 16 }),
      },
    });
    expect(libraryPanel.ok(), await libraryPanel.text()).toBe(true);

    const dashboard = await request.post('/api/dashboards/db', {
      data: {
        dashboard: {
          title: `LogsTable system transformations ${LIBRARY_PANEL_UID}`,
          templating: { list: [customVariable('source', false), customVariable('app', true)] },
          panels: [
            logsPanel({ id: 1, title: 'Logs', variable: 'source', y: 0 }),
            {
              ...logsPanel({ id: 2, title: 'Logs of $app', variable: 'app', y: 8 }),
              repeat: 'app',
              repeatDirection: 'h',
              maxPerRow: 2,
            },
            {
              id: 3,
              title: 'Library logs',
              gridPos: { x: 0, y: 16, w: 12, h: 8 },
              libraryPanel: { uid: LIBRARY_PANEL_UID, name: LIBRARY_PANEL_UID },
            },
          ],
        },
      },
    });
    expect(dashboard.ok(), await dashboard.text()).toBe(true);
    dashboardUid = (await dashboard.json()).uid;
  });

  test.afterAll(async ({ request }) => {
    // The library panel cannot be deleted while a dashboard uses it.
    if (dashboardUid) {
      await request.delete(`/api/dashboards/uid/${dashboardUid}`);
    }
    await request.delete(`/api/library-elements/${LIBRARY_PANEL_UID}`);
  });

  test('A data update replaces the label columns', async ({ gotoDashboardPage, page, selectors }) => {
    const dashboardPage = await gotoDashboardPage({ uid: dashboardUid });
    const panel = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.title('Logs'));
    await expectLabelColumns(panel, 'web');

    await dashboardPage
      .getByGrafanaSelector(selectors.pages.Dashboard.SubMenu.submenuItemLabels('source'))
      .locator('..')
      .locator('input')
      .click();
    await page.getByRole('option', { name: 'db', exact: true }).click();

    await expectLabelColumns(panel, 'db');
    await expect(panel.getByRole('checkbox', { name: 'web_id' }), 'the old label is gone').toHaveCount(0);
  });

  test('Each repeated panel has the label columns of its own data', async ({ gotoDashboardPage, selectors }) => {
    const dashboardPage = await gotoDashboardPage({ uid: dashboardUid });

    for (const app of ['web', 'db']) {
      const panel = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.title(`Logs of ${app}`));
      await expectLabelColumns(panel, app);
    }
  });

  test('A library panel has label columns', async ({ gotoDashboardPage, selectors }) => {
    const dashboardPage = await gotoDashboardPage({ uid: dashboardUid });
    const panel = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.title('Library logs'));

    await panel.scrollIntoViewIfNeeded();
    await expectLabelColumns(panel, 'web');
  });

  test('A duplicated panel has label columns', async ({ gotoDashboardPage, page, selectors }) => {
    const dashboardPage = await gotoDashboardPage({ uid: dashboardUid });
    const panels = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.title('Logs'));
    await expectLabelColumns(panels, 'web');

    await dashboardPage.getByGrafanaSelector(selectors.components.NavToolbar.editDashboard.editButton).click();
    await new PanelEditActions(
      page,
      panels.getByTestId(selectors.components.Panels.Panel.headerContainer),
      'Logs'
    ).duplicate();

    await expect(panels).toHaveCount(2);
    await expectLabelColumns(panels.first(), 'web');
    await expectLabelColumns(panels.last(), 'web');
  });

  test('Switching the visualization removes the label columns, and switching back restores them', async ({
    gotoPanelEditPage,
    page,
    selectors,
  }) => {
    test.slow();

    // The logs table is not in the panel picker yet.
    await page.addInitScript(() => {
      const showLogsTable = () => {
        const logsTable = window.grafanaBootData?.settings?.panels?.logstable;
        if (logsTable) {
          logsTable.hideFromList = false;
        } else {
          setTimeout(showLogsTable, 1);
        }
      };
      showLogsTable();
    });

    const panelEditPage = await gotoPanelEditPage({ dashboard: { uid: dashboardUid }, id: '1' });
    const panel = panelEditPage.getByGrafanaSelector(selectors.components.Panels.Panel.title('Logs'));
    await expectLabelColumns(panel, 'web');

    await panelEditPage.setVisualization('Table');
    await expect(panel.getByRole('columnheader')).toHaveText([/timestamp/, /body/, /labels/]);

    await panelEditPage.setVisualization('Logs Table');
    await expectLabelColumns(panel, 'web');
  });
});

test.describe('Panels test: LogsTable - system transformation outputs', { tag: ['@panels', '@logstable'] }, () => {
  const LABEL_COLUMNS = [/Host name/, /timestamp/];
  let dashboardUid: string;

  test.beforeEach(async ({ request }) => {
    const dashboard = await request.post('/api/dashboards/db', {
      data: {
        dashboard: {
          title: `LogsTable system transformation outputs ${crypto.randomUUID()}`,
          // A public dashboard queries the saved time range.
          time: { from: 'now-6h', to: 'now' },
          panels: [backendLogsPanel()],
        },
      },
    });
    expect(dashboard.ok(), await dashboard.text()).toBe(true);
    dashboardUid = (await dashboard.json()).uid;
  });

  test.afterEach(async ({ request }) => {
    await request.delete(`/api/dashboards/uid/${dashboardUid}`);
  });

  test('CSV export has the label columns', async ({ gotoDashboardPage, page, selectors }) => {
    const dashboardPage = await gotoDashboardPage({ uid: dashboardUid });
    const { menuItems } = selectors.components.Panels.Panel;

    await openPanelMoreActions(dashboardPage, selectors, 'Logs');
    await dashboardPage.getByGrafanaSelector(menuItems('Inspect')).hover();
    await dashboardPage.getByGrafanaSelector(menuItems('Data')).click();
    // The inspector shows the query result until this is on.
    await page.getByRole('button', { name: 'Expand query row' }).click();
    await page.getByText('Apply panel transformations').click();

    const downloadPromise = page.waitForEvent('download');
    await page.getByRole('button', { name: 'Download CSV' }).click();
    const [header] = (await readFile(await (await downloadPromise).path(), 'utf8')).split('\n');

    expect(header).toContain('"container_id","Host name","level"');
  });

  test('The page that image rendering loads has the label columns', async ({ page, selectors }) => {
    await page.goto(`/d-solo/${dashboardUid}?panelId=1&render=1`);

    const panel = page.getByTestId(selectors.components.Panels.Panel.title('Logs'));
    await expect(panel.getByRole('columnheader')).toHaveText(LABEL_COLUMNS);
  });

  test('A public dashboard has the label columns for a visitor who is not signed in', async ({
    page,
    request,
    selectors,
  }) => {
    const response = await request.post(`/api/dashboards/uid/${dashboardUid}/public-dashboards`, {
      data: { isEnabled: true },
    });
    expect(response.ok(), await response.text()).toBe(true);
    const { accessToken, uid } = await response.json();

    await page.context().clearCookies();
    await page.goto(`/public-dashboards/${accessToken}`);

    const panel = page.getByTestId(selectors.components.Panels.Panel.title('Logs'));
    await expect(panel.getByRole('columnheader')).toHaveText(LABEL_COLUMNS);
    expect(await page.evaluate(() => window.grafanaBootData.user.isSignedIn)).toBe(false);

    await request.delete(`/api/dashboards/uid/${dashboardUid}/public-dashboards/${uid}`);
  });

  for (const enabled of [true, false]) {
    test(`Saving a dashboard keeps only the transformations of the user, with the flag ${enabled ? 'on' : 'off'}`, async ({
      gotoDashboardPage,
      page,
      request,
      selectors,
    }) => {
      // `test.use({ openFeature })` applies to the whole file. A flag in localStorage takes precedence over it.
      await page.addInitScript(
        (value) => localStorage.setItem('grafana.openfeature.grafana.panelPluginTransformations', value),
        String(enabled)
      );
      const dashboardPage = await gotoDashboardPage({ uid: dashboardUid });
      const panels = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.title('Logs'));
      // With the flag off the panel extracts the labels itself, after the rename, so the rename has no effect.
      await expect(panels.getByRole('columnheader')).toHaveText(enabled ? LABEL_COLUMNS : [/hostname/, /timestamp/]);

      // Duplicating makes a change to save, and a copy that could have picked up the system transformation.
      await dashboardPage.getByGrafanaSelector(selectors.components.NavToolbar.editDashboard.editButton).click();
      await new PanelEditActions(
        page,
        panels.getByTestId(selectors.components.Panels.Panel.headerContainer),
        'Logs'
      ).duplicate();
      await expect(panels).toHaveCount(2);
      await dashboardPage.getByGrafanaSelector(selectors.components.NavToolbar.editDashboard.saveButton).click();
      await dashboardPage.getByGrafanaSelector(selectors.components.Drawer.DashboardSaveDrawer.saveButton).click();
      await expect(page.getByText('Dashboard saved')).toBeVisible();

      const { dashboard } = await (await request.get(`/api/dashboards/uid/${dashboardUid}`)).json();
      const { transformations } = backendLogsPanel();
      expect(dashboard.panels).toEqual([
        expect.objectContaining({ transformations }),
        expect.objectContaining({ transformations }),
      ]);
    });
  }
});

/** Public dashboards query the backend and have no variables, so this panel uses neither raw frames nor variables. */
function backendLogsPanel() {
  const panel = logsPanel({ id: 1, title: 'Logs', variable: '', y: 0 });

  return {
    ...panel,
    options: { displayedFields: ['hostname', 'timestamp'], showHeader: true },
    targets: [{ refId: 'A', datasource: panel.datasource, scenarioId: 'logs', lines: 1, levelColumn: true }],
    transformations: [
      {
        id: 'organize',
        options: { excludeByName: {}, indexByName: {}, renameByName: { hostname: 'Host name' } },
      },
    ],
  };
}

/** The rename only reaches the label column when labels are extracted before the transformations of the user. */
async function expectLabelColumns(panel: Locator, app: string) {
  await expect(panel.getByRole('columnheader')).toHaveText([/Service name/, /timestamp/]);
  // The first cell also has the "Show details" button.
  await expect(panel.getByRole('gridcell', { name: `Show details ${app}`, exact: true })).toBeVisible();
  await expect(panel.getByRole('checkbox', { name: `${app}_id`, exact: true })).toBeAttached();
}

function customVariable(name: string, multi: boolean) {
  const values = ['web', 'db'];

  return {
    name,
    type: 'custom',
    query: values.join(','),
    multi,
    current: multi ? { text: values, value: values } : { text: 'web', value: 'web' },
  };
}

/** A logs table with one log line. The value of `variable` is in a label value and in a label name. */
function logsPanel({ id, title, variable, y }: { id: number; title: string; variable: string; y: number }) {
  const frame = {
    meta: { type: 'log-lines', typeVersion: [0, 0] },
    fields: [
      { name: 'timestamp', type: 'time', config: {}, values: [1770403365440] },
      { name: 'body', type: 'string', config: {}, values: ['GET /api/health 200'] },
      {
        name: 'labels',
        type: 'other',
        config: {},
        values: [{ service: `\${${variable}}`, [`\${${variable}}_id`]: '1' }],
      },
    ],
  };
  const datasource = { type: 'grafana-testdata-datasource', uid: 'PD8C576611E62080A' };

  return {
    id,
    title,
    type: 'logstable',
    datasource,
    gridPos: { x: 0, y, w: 12, h: 8 },
    options: { displayedFields: ['service', 'timestamp'], showHeader: true },
    fieldConfig: { defaults: {}, overrides: [] },
    targets: [{ refId: 'A', datasource, scenarioId: 'raw_frame', rawFrameContent: JSON.stringify([frame]) }],
    transformations: [
      {
        id: 'organize',
        options: { excludeByName: {}, indexByName: {}, renameByName: { service: 'Service name' } },
      },
    ],
  };
}
