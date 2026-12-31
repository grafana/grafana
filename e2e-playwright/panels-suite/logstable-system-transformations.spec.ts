import { test, expect } from '@grafana/plugin-e2e';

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
