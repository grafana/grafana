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

  test.describe('fixed text size taller than the panel', () => {
    for (const { panelId, text, scenario } of [
      { panelId: '2', text: '42', scenario: 'value in the wide layout' },
      { panelId: '3', text: '42', scenario: 'value in the stacked layout' },
      { panelId: '4', text: '0%', scenario: 'percent change in the wide layout' },
    ]) {
      test(`splits the overflow evenly above and below the ${scenario}`, async ({ gotoDashboardPage, selectors }) => {
        const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID });
        const content = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.content, {
          root: dashboardPage.getPanelById(panelId).locator,
        });
        const textElement = content.getByText(text, { exact: true });
        await expect(textElement, 'stat text is rendered').toBeVisible();

        const overflow = await getVerticalOverflow(content, textElement);
        expect(overflow.top, 'text overflows the top of the panel').toBeGreaterThan(0);
        expect(overflow.bottom, 'text overflows the bottom of the panel').toBeGreaterThan(0);
        expect(Math.abs(overflow.top - overflow.bottom), 'overflow is split evenly').toBeLessThanOrEqual(2);
      });
    }
  });

  test('keeps a stacked title and value centered when the gap between them makes the text taller than the panel', async ({
    gotoDashboardPage,
    selectors,
  }) => {
    const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID });
    const content = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.content, {
      root: dashboardPage.getPanelById('5').locator,
    });
    const stat = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Visualization.BigValue.container, {
      root: content,
    });
    const title = content.getByText('Load', { exact: true });
    const value = content.getByText('25', { exact: true });
    await expect(title, 'stat title is rendered').toBeVisible();
    await expect(value, 'stat value is rendered').toBeVisible();

    // only the gap may push the text past the stat's inner height, otherwise this would pass without counting the gap
    const innerHeight = await stat.evaluate((el) => {
      const style = getComputedStyle(el);
      return el.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom);
    });
    const titleBox = await title.boundingBox();
    const valueBox = await value.boundingBox();
    if (!titleBox || !valueBox) {
      throw new Error('title or value has no bounding box');
    }
    // 1px tolerance matches the overflow check in BigValueLayout
    expect(titleBox.height + valueBox.height, 'title and value fit without the gap').toBeLessThanOrEqual(
      innerHeight + 1
    );
    expect(valueBox.y + valueBox.height - titleBox.y, 'title, gap and value are taller than the stat').toBeGreaterThan(
      innerHeight + 1
    );

    // negative overflow is the space between the text and that edge of the panel
    const titleOverflow = await getVerticalOverflow(content, title);
    const valueOverflow = await getVerticalOverflow(content, value);
    expect(
      Math.abs(titleOverflow.top - valueOverflow.bottom),
      'space above the title matches the space below the value'
    ).toBeLessThanOrEqual(1);
  });

  test('keeps a fixed-size value that just fits inside the content area below a titled panel header', async ({
    gotoDashboardPage,
    selectors,
  }) => {
    const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID });
    const content = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.content, {
      root: dashboardPage.getPanelById('7').locator,
    });
    const value = content.getByText('42', { exact: true });
    await expect(value, 'stat value is rendered').toBeVisible();

    // dashboards always render the panel subheader, usually empty. If the empty subheader takes up its 8px
    // bottom padding again, the content area shrinks while the overflow stays symmetric, so check both edges.
    const contentBox = await content.boundingBox();
    const valueBox = await value.boundingBox();
    if (!contentBox || !valueBox) {
      throw new Error('content or value has no bounding box');
    }
    expect(contentBox.height - valueBox.height, 'value leaves less room than an empty subheader takes').toBeLessThan(8);

    const overflow = await getVerticalOverflow(content, value);
    expect(overflow.top, 'value does not overflow the top of the content area').toBeLessThanOrEqual(0);
    expect(overflow.bottom, 'value does not overflow the bottom of the content area').toBeLessThanOrEqual(0);
  });

  test('clips values that overflow evenly so they do not paint over the panel header', async ({
    gotoDashboardPage,
    selectors,
  }) => {
    const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID });
    const panel = dashboardPage.getPanelById('6').locator;
    const content = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.content, { root: panel });
    const headerTitle = panel.getByRole('heading', { name: 'Oversized values below panel header' });
    const value = content.getByText('95.8', { exact: true });
    await expect(headerTitle, 'panel header title is rendered').toBeVisible();
    await expect(value, 'stat value is rendered').toBeVisible();

    // without overflow above the panel content, nothing could cover the header and this test would prove nothing
    const overflow = await getVerticalOverflow(content, value);
    expect(overflow.top, 'value overflows the top of the panel content').toBeGreaterThan(0);

    const headerTitleIsTopmost = await headerTitle.evaluate((el) => {
      const rect = el.getBoundingClientRect();
      const topmost = document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2);
      return el.contains(topmost);
    });
    expect(headerTitleIsTopmost, 'panel header title is not covered by the stat value').toBe(true);
  });
});
