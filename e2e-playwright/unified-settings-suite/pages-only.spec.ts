import { expect, test } from '@playwright/test';

import { adminNav, login, openSettingsOverview, shot } from './helpers';

test('a pages-only plugin links to its own config page and keeps the Administration panel', async ({ page }) => {
  await login(page);
  await openSettingsOverview(page);
  const nav = adminNav(page);
  const item = nav.getByRole('link', { name: 'Synthetics', exact: true });
  await expect(item).toHaveAttribute('href', '/a/grafana-synthetic-monitoring-app/config');
  await item.click();
  await expect(page).toHaveURL(/\/a\/grafana-synthetic-monitoring-app\/config/);
  await expect(nav).toBeVisible();
  await expect(nav.getByRole('link', { name: 'Synthetics', exact: true })).toHaveAttribute('aria-current', 'page');
  await shot(page, 'pages-only-synthetics');
});
