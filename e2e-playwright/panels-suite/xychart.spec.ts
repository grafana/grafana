import { test, expect } from '@grafana/plugin-e2e';

const DASHBOARD_UID = 'fdn48fmz8f94wc';
const COLOR_DASHBOARD_UID = 'cb67db43-dd72-4ada-a313-53f46c20adcc';

test.use({
  viewport: { width: 1280, height: 2000 },
});

test.describe('Panels test: XYChart', { tag: ['@panels', '@xychart'] }, () => {
  test('renders successfully', async ({ gotoDashboardPage, selectors, page }) => {
    const dashboardPage = await gotoDashboardPage({
      uid: DASHBOARD_UID,
    });

    const panelTitle = page.getByRole('heading', { name: 'MPG vs Acceleration (by Country)', level: 2 });
    await expect(panelTitle, 'first panel is visible').toBeVisible();

    const lastPanelTitle = page.getByRole('heading', { name: 'XY with time', level: 2 });
    await expect(lastPanelTitle, 'last panel is visible').toBeVisible();

    const errorInfo = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.headerCornerInfo('error'));
    await expect(errorInfo, 'no errors in the panels').toBeHidden();
  });

  test('is accessible', { tag: ['@a11y'] }, async ({ gotoDashboardPage, scanForA11yViolations, selectors, page }) => {
    await gotoDashboardPage({
      uid: DASHBOARD_UID,
      queryParams: new URLSearchParams({ editPanel: '8' }),
    });

    await expect(page.getByRole('button', { name: 'USA', exact: true }), 'USA legend item is visible').toBeVisible();

    const report = await scanForA11yViolations({
      include: `[data-testid="${selectors.components.Panels.Panel.title('MPG vs Acceleration (by Country)')}"]`,
    });
    expect(report).toHaveNoA11yViolations();
  });

  test('"no data" shows panel error message', async ({ gotoDashboardPage, selectors, page }) => {
    const dashboardPage = await gotoDashboardPage({
      uid: DASHBOARD_UID,
      queryParams: new URLSearchParams({ editPanel: '16' }),
    });

    const xyChartUplot = page.locator('.uplot');
    await expect(xyChartUplot, 'xychart uplot does not appear for empty data').toBeHidden();

    const emptyMessage = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.PanelDataErrorMessage);
    await expect(emptyMessage, 'empty panel message is shown').toBeVisible();
  });

  test('legend items are visible', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({
      uid: DASHBOARD_UID,
      queryParams: new URLSearchParams({ editPanel: '8' }),
    });

    await expect(page.getByRole('button', { name: 'USA', exact: true }), 'USA legend item is visible').toBeVisible();
    await expect(
      page.getByRole('button', { name: 'Europe', exact: true }),
      'Europe legend item is visible'
    ).toBeVisible();
    await expect(
      page.getByRole('button', { name: 'Japan', exact: true }),
      'Japan legend item is visible'
    ).toBeVisible();
  });

  test('series mapping options are accessible in edit mode', async ({ gotoDashboardPage, selectors, page }) => {
    const dashboardPage = await gotoDashboardPage({
      uid: DASHBOARD_UID,
      queryParams: new URLSearchParams({ editPanel: '8' }),
    });

    const seriesMappingLabel = dashboardPage.getByGrafanaSelector(
      selectors.components.PanelEditor.OptionsPane.fieldLabel('XY Chart Series mapping')
    );
    await expect(seriesMappingLabel, 'series mapping option is visible').toBeVisible();
    await expect(seriesMappingLabel.locator('text=Auto'), 'auto is selected by default').toBeVisible();
  });

  test('point options are accessible in edit mode', async ({ gotoDashboardPage, selectors, page }) => {
    const dashboardPage = await gotoDashboardPage({
      uid: DASHBOARD_UID,
      queryParams: new URLSearchParams({ editPanel: '8' }),
    });

    const showLabel = dashboardPage.getByGrafanaSelector(
      selectors.components.PanelEditor.OptionsPane.fieldLabel('XY Chart Show')
    );
    await expect(showLabel, 'show option is visible').toBeVisible();

    const pointSizeLabel = dashboardPage.getByGrafanaSelector(
      selectors.components.PanelEditor.OptionsPane.fieldLabel('XY Chart Point size')
    );
    await expect(pointSizeLabel, 'point size option is visible').toBeVisible();
  });

  // Coloring points by a field value compiles per-value color functions via `new Function(...)`
  // in scatter.ts (fieldValueColors). These panels exercise that path: thresholds (panel 13)
  // and value mappings (panel 14). Both render only if the compiled functions execute, so a
  // blocked `unsafe-eval` CSP would surface here as a panel error / missing uplot.
  for (const { id, title } of [
    { id: '13', title: 'Color by field (threshold)' },
    { id: '14', title: 'Color by field (value mappings)' },
  ]) {
    test(`renders points colored by field value (${title})`, async ({ gotoDashboardPage, selectors, page }) => {
      const dashboardPage = await gotoDashboardPage({
        uid: DASHBOARD_UID,
        queryParams: new URLSearchParams({ editPanel: id }),
      });

      const xyChartUplot = page.locator('.uplot');
      await expect(xyChartUplot, 'xychart uplot renders with field-value coloring').toBeVisible();

      const errorInfo = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.headerCornerInfo('error'));
      await expect(errorInfo, 'no error in the panel').toBeHidden();
    });
  }

  test('legend shows the colors of the color scheme and the overrides', async ({ gotoDashboardPage, selectors }) => {
    const dashboardPage = await gotoDashboardPage({ uid: COLOR_DASHBOARD_UID });

    const blue = 'rgb(87, 148, 242)';
    const green = 'rgb(115, 191, 105)';
    const yellow = 'rgb(242, 204, 12)';
    const orange = 'rgb(255, 152, 48)';

    for (const { title, colors } of [
      { title: 'Standard options: Single color', colors: { y: blue, z: blue } },
      {
        title: 'Standard options: Shades of a color',
        colors: { y: green, z: 'rgb(128, 206, 120)', a: 'rgb(98, 182, 84)', b: 'rgb(140, 221, 135)' },
      },
      { title: 'Standard options: Classic palette', colors: { y: green, z: yellow } },
      { title: 'Standard options: Single color + Mapping: Fixed color', colors: { y: orange, z: green } },
      { title: 'Standard options: Shades of color + Mapping: Fixed color', colors: { y: orange, z: green } },
      { title: 'Standard options: Classic palette + Mapping: Fixed color', colors: { y: orange, z: green } },
    ]) {
      const panel = dashboardPage.getPanelByTitle(title).locator;

      for (const [name, color] of Object.entries(colors)) {
        const legendItem = dashboardPage.getByGrafanaSelector(selectors.components.VizLegend.seriesName(name), {
          root: panel,
        });
        await expect(legendItem.getByTestId('series-icon'), `${title}: ${name}`).toHaveCSS('background-color', color);
      }
    }
  });

  test('shades follow the base color when a color field is set', async ({ gotoPanelEditPage, selectors, page }) => {
    const panelEditPage = await gotoPanelEditPage({ dashboard: { uid: COLOR_DASHBOARD_UID }, id: '4' });
    const getLegendItem = (name: string) =>
      panelEditPage.getByGrafanaSelector(selectors.components.VizLegend.seriesName(name));
    const legendIcon = getLegendItem('y').getByTestId('series-icon');

    await page.getByRole('combobox', { name: 'Color field' }).click();
    await page.getByRole('option', { name: 'z', exact: true }).click();
    await expect(getLegendItem('z'), 'color field is not a series').toBeHidden();
    await expect(legendIcon, 'saved base color').toHaveCSS('background-color', 'rgb(115, 191, 105)');

    await panelEditPage.getStandardOptions().getColorPicker('Color scheme').selectOption('#F2495C');
    await expect(legendIcon, 'new base color').toHaveCSS('background-color', 'rgb(242, 73, 92)');
  });

  test.skip('tooltip interactions', async ({ gotoDashboardPage, selectors, page }) => {
    const dashboardPage = await gotoDashboardPage({
      uid: DASHBOARD_UID,
    });

    const panel1 = page.getByRole('region', { name: 'MPG vs Acceleration (by Country)' });
    await panel1.scrollIntoViewIfNeeded();
    await expect(panel1, 'panel 1 is visible').toBeVisible();

    const xyChartUplot = panel1.locator('.uplot').first();
    await xyChartUplot.waitFor({ state: 'visible', timeout: 5000 });

    const tooltip = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Visualization.Tooltip.Wrapper);
    await expect(tooltip, 'tooltip appears on click').not.toBeVisible();

    const panel = dashboardPage.getByGrafanaSelector(
      selectors.components.Panels.Panel.title('MPG vs Acceleration (by Country)')
    );
    // assert panel is visible and `u-over` is in the document
    await expect(panel.locator('.u-over')).toBeVisible();
    // Click a known element position within the panel
    await panel.locator('.u-over').click({ position: { x: 80, y: 100 } });
    await expect(tooltip, 'tooltip appears on click').toBeVisible({ timeout: 3000 });
  });
});
