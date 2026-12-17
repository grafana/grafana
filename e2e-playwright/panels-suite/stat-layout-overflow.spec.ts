import { type Locator } from '@playwright/test';

import { test, expect } from '@grafana/plugin-e2e';

const DASHBOARD_UID = 'panel-stat-layout-overflow';
const TITLE = 'Overall Service Api Latency kv-production-eastus-01';

test.use({
  // whether the unit wraps depends on the panel width, which is a fraction of the window width
  viewport: { width: 1440, height: 900 },
});

/**
 * How far `target` extends past the top and bottom edges of `container`, in px.
 * Positive values mean the target overflows that edge. Both rects are read in one
 * evaluation so a reflow cannot land between the two measurements.
 */
async function getVerticalOverflow(container: Locator, target: Locator) {
  const targetHandle = await target.elementHandle();
  return container.evaluate((containerEl, targetEl) => {
    if (!targetEl) {
      throw new Error('target element not found');
    }
    const outer = containerEl.getBoundingClientRect();
    const inner = targetEl.getBoundingClientRect();
    return { top: outer.top - inner.top, bottom: inner.bottom - outer.bottom };
  }, targetHandle);
}

test.describe('Panels test: Stat layout overflow', { tag: ['@panels', '@stat'] }, () => {
  test('keeps the title visible when a fixed-size value wraps its unit onto a new line', async ({
    gotoDashboardPage,
    selectors,
  }) => {
    const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID });
    const content = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.content, {
      root: dashboardPage.getPanelById('1').locator,
    });
    const title = content.getByText(TITLE, { exact: true });
    const unit = content.getByText('requests per second per instance');
    await expect(title, 'stat title is rendered').toBeVisible();
    await expect(unit, 'stat unit is rendered').toBeVisible();

    // without overflow every alignment keeps the title in view, so this test would prove nothing
    await expect
      .poll(
        async () => {
          const titleOverflow = await getVerticalOverflow(content, title);
          const unitOverflow = await getVerticalOverflow(content, unit);
          return titleOverflow.top + unitOverflow.bottom;
        },
        { message: 'the wrapped unit makes the title, value and unit taller than the panel' }
      )
      .toBeGreaterThan(0);

    const titleOverflow = await getVerticalOverflow(content, title);
    expect(titleOverflow.top, 'title does not overflow the top of the panel').toBeLessThanOrEqual(0);
    expect(titleOverflow.bottom, 'title does not overflow the bottom of the panel').toBeLessThanOrEqual(0);
  });

  test.describe('fixed value size taller than the panel', () => {
    for (const { panelId, layout } of [
      { panelId: '2', layout: 'wide' },
      { panelId: '3', layout: 'stacked' },
    ]) {
      test(`splits the overflow evenly above and below the value in the ${layout} layout`, async ({
        gotoDashboardPage,
        selectors,
      }) => {
        // @todo remove test.fail() when the fix for clipped fixed-size stat values (#140830) is merged.
        // Until then `safe center` pushes all of the overflow below the value, clipping its bottom half.
        test.fail();

        const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID });
        const content = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.content, {
          root: dashboardPage.getPanelById(panelId).locator,
        });
        const valueText = content.getByText('42', { exact: true });
        await expect(valueText, 'stat value is rendered').toBeVisible();

        const overflow = await getVerticalOverflow(content, valueText);
        expect(overflow.top, 'value overflows the top of the panel').toBeGreaterThan(0);
        expect(overflow.bottom, 'value overflows the bottom of the panel').toBeGreaterThan(0);
        expect(Math.abs(overflow.top - overflow.bottom), 'overflow is split evenly').toBeLessThanOrEqual(2);
      });
    }
  });
});
