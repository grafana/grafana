import { test, expect } from '@grafana/plugin-e2e';

import dashboard from '../dashboards/SharedEChartsDashboard.json';

test.beforeAll(async ({ request }) => {
  const response = await request.post('/api/dashboards/import', {
    data: { dashboard, folderUid: '', overwrite: true, inputs: [] },
  });
  expect(response.ok()).toBe(true);
});

test('renders a pie using the host ECharts runtime', { tag: ['@panels'] }, async ({ page, gotoDashboardPage }) => {
  await gotoDashboardPage({ uid: dashboard.uid });
  const chart = page.getByRole('img', { name: 'Shared ECharts pie' });
  await expect(chart).toBeVisible();
  await expect(chart.locator('canvas')).toBeVisible();
  await expect
    .poll(() =>
      chart.locator('canvas').evaluate((canvas: HTMLCanvasElement) => {
        const context = canvas.getContext('2d');
        if (!context) {
          return false;
        }
        const pixels = context.getImageData(0, 0, canvas.width, canvas.height).data;
        return pixels.some((value, index) => index % 4 === 3 && value > 0);
      })
    )
    .toBe(true);
});
