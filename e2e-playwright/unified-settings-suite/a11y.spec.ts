import { expect, test, type Page } from '@playwright/test';
import * as fs from 'fs';
import * as path from 'path';

import { POC, login, openSettingsOverview, openSettingsPage } from './helpers';

function axePath() {
  // repo root node_modules, found from this file's location
  let dir = __dirname;
  for (let i = 0; i < 6; i++) {
    const candidate = path.join(dir, 'node_modules/axe-core/axe.min.js');
    if (fs.existsSync(candidate)) {
      return candidate;
    }
    dir = path.dirname(dir);
  }
  throw new Error('axe-core not found in any parent node_modules');
}

async function violations(page: Page) {
  await page.addScriptTag({ path: axePath() });
  const result = await page.evaluate(async () => {
    // @ts-expect-error injected global
    const r = await window.axe.run(document, { resultTypes: ['violations'] });
    return r.violations.map((v: { id: string; impact: string; help: string; nodes: Array<{ target: string[] }> }) => ({
      id: v.id,
      impact: v.impact,
      help: v.help,
      nodes: v.nodes.map((n) => n.target.join(' ')).slice(0, 5),
    }));
  });
  // `region` is a known gap of the page chrome and not part of this feature
  return result.filter((v) => (v.impact === 'serious' || v.impact === 'critical') && v.id !== 'region');
}

test.describe('unified settings: axe smoke', () => {
  test.beforeEach(async ({ page }) => {
    await login(page);
  });

  test('overview has no serious or critical violations', async ({ page }) => {
    await openSettingsOverview(page);
    await expect(page.locator('#settings-group-ai')).toBeVisible();
    expect(await violations(page)).toEqual([]);
  });

  test('a schema form page has no serious or critical violations', async ({ page }) => {
    await openSettingsPage(page, POC);
    await expect(page.locator('#settings-input-url')).toBeVisible();
    expect(await violations(page)).toEqual([]);
  });
});
