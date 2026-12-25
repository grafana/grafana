import { type Locator, type Page } from '@playwright/test';

import { test, expect, type DashboardPage, type E2ESelectorGroups } from '@grafana/plugin-e2e';

test.use({
  featureToggles: {
    sqlExpressions: true,
  },
  // queryEditorNext uses OpenFeature (OFREP), not legacy config.featureToggles
  openFeature: {
    flags: {
      queryEditorNext: true,
    },
  },
});

// These flows exercise the single-card view, which users now only get after leaving stacked view.
test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem('grafana.dashboard.query-editor-next.stacked-view', 'false');
  });
});

const DASHBOARD_UID = '5SdHCadmz';
const PANEL_ID = '3';

function editPanelUrl() {
  return new URLSearchParams({ editPanel: PANEL_ID });
}

function addQueryButton(page: Page) {
  return page.getByRole('button', { name: 'Add query', exact: true });
}

function moreAddOptionsButton(page: Page) {
  return page.getByRole('button', { name: 'More add options' });
}

function addTransformationButton(page: Page) {
  return page.getByLabel('Add transformation');
}

// Playwright clicks the center of an element, but hovering a card flies its hover actions
// out over the right half — on a narrow sidebar they cover that center point and swallow
// the click. Aim at the card's leading icon (datasource logo or type icon) instead, which
// the actions never cover. The click bubbles to the card's own handlers.
function clickSidebarCard(card: Locator, options?: { delay?: number }) {
  return card.locator('img, svg').first().click(options);
}

// Selected state lives on the card's select control, not the card container that also holds the actions.
function cardSelectControl(card: Locator) {
  return card.locator('[role="button"][aria-pressed]');
}

async function switchDatasource(
  dashboardPage: DashboardPage,
  page: Page,
  selectors: E2ESelectorGroups,
  datasourceName: string
) {
  // Datasource picker is only rendered for datasource-backed query cards (not expressions).
  const queryACard = page.locator('[data-query-sidebar-card="A"]').first();
  if ((await queryACard.count()) > 0) {
    await clickSidebarCard(queryACard);
    await expect(cardSelectControl(queryACard)).toHaveAttribute('aria-pressed', 'true');
  }

  const dataSourceInput = dashboardPage.getByGrafanaSelector(selectors.components.DataSourcePicker.inputV2);
  await expect(dataSourceInput).toBeVisible();
  await dataSourceInput.fill(datasourceName);

  const dataSourceList = dashboardPage.getByGrafanaSelector(selectors.components.DataSourcePicker.dataSourceList);
  await expect(dataSourceList).toBeVisible();
  await dataSourceList.getByText(datasourceName).first().click();
}

async function ensureTestDataDatasource(dashboardPage: DashboardPage, page: Page, selectors: E2ESelectorGroups) {
  const testDataScenarioSelect = page.getByRole('combobox', { name: 'Scenario' });
  if ((await testDataScenarioSelect.count()) === 0) {
    await switchDatasource(dashboardPage, page, selectors, 'gdev-testdata');
  }
  await expect(testDataScenarioSelect.first()).toBeVisible();
  return testDataScenarioSelect;
}

test.describe('Query Editor Next: Accessibility', { tag: ['@panels', '@queryEditorNext', '@a11y'] }, () => {
  test('keeps expression menu semantics and background resize handles accessible', async ({
    gotoDashboardPage,
    page,
    scanForA11yViolations,
  }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    const handles = page.getByRole('separator', { name: 'Pane resize widget', includeHidden: true });
    await expect(handles).toHaveCount(3);
    const optionsHandle = handles.last();
    await expect(optionsHandle).toHaveAttribute('tabindex', '0');

    const addOptions = moreAddOptionsButton(page);
    await addOptions.click();
    await expect(page.getByRole('menuitem', { name: 'Add expression' })).toBeVisible();
    await expect(optionsHandle).toHaveAttribute('tabindex', '-1');

    const report = await scanForA11yViolations({
      include: ['[role="menu"]', '[role="separator"][aria-label="Pane resize widget"]'],
      options: { runOnly: ['aria-required-parent', 'aria-hidden-focus'] },
    });
    expect(report).toHaveNoA11yViolations();

    await page.keyboard.press('Escape');
    await expect(addOptions).toHaveAttribute('aria-expanded', 'false');
    await expect(optionsHandle).toHaveAttribute('tabindex', '0');
    await optionsHandle.focus();
    await expect(optionsHandle).toBeFocused();
  });

  test('sidebar buttons meet the minimum target size', async ({ gotoDashboardPage, page, scanForA11yViolations }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await addQueryButton(page).click();
    await expect(page.locator('[data-query-sidebar-card="B"]')).toBeVisible();

    const cardA = page.locator('[data-query-sidebar-card="A"]');
    await cardA.hover();
    await expect(cardA.getByRole('button', { name: 'Duplicate Query' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Add below A' })).toBeVisible();

    const report = await scanForA11yViolations({
      // One comma-separated selector: axe reads an array as a path into frames.
      include: '[data-query-sidebar-card], [data-add-button], button[aria-label="More add options"]',
      options: { runOnly: ['target-size'] },
    });
    expect(report).toHaveNoA11yViolations();
  });
});

// ---------------------------------------------------------------------------
// Layout & Navigation
// ---------------------------------------------------------------------------
test.describe('Query Editor Next: Layout & Navigation', { tag: ['@panels', '@queryEditorNext'] }, () => {
  test('renders the new editor layout with sidebar instead of classic tabs', async ({
    gotoDashboardPage,
    selectors,
    page,
  }) => {
    const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await expect(dashboardPage.getByGrafanaSelector(selectors.components.PanelEditor.General.content)).toBeVisible();

    const viewToggle = page.getByRole('radiogroup', { name: 'View' });
    await expect(viewToggle).toBeVisible();
    await expect(viewToggle.getByRole('radio', { name: 'Data' })).toBeVisible();
    await expect(viewToggle.getByRole('radio', { name: /Alerts/ })).toBeVisible();

    await expect(page.getByRole('tab', { name: /Queries/i })).toHaveCount(0);
    await expect(page.getByRole('tab', { name: /Transformations/i })).toHaveCount(0);

    await expect(page.getByRole('button', { name: 'Queries & Expressions' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Transformations' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Query options', exact: true })).toBeVisible();
  });

  test('sidebar can toggle between mini and full size', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    const toggleButton = page.getByRole('button', { name: 'Toggle sidebar size' });
    await expect(toggleButton).toBeVisible();

    const viewToggle = page.getByRole('radiogroup', { name: 'View' });
    await expect(viewToggle).toBeVisible();

    await toggleButton.click();
    await expect(page.locator('[data-query-sidebar-card="A"]')).toBeVisible();

    await toggleButton.click();
    await expect(viewToggle).toBeVisible();
  });

  test('can toggle between Data and Alerts views', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await expect(page.getByText('Queries & Expressions')).toBeVisible();

    const viewToggle = page.getByRole('radiogroup', { name: 'View' });
    await viewToggle.getByRole('radio', { name: /Alerts/ }).click();
    await expect(page.getByText('Queries & Expressions')).toBeHidden();

    await viewToggle.getByRole('radio', { name: 'Data' }).click();
    await expect(page.getByText('Queries & Expressions')).toBeVisible();
  });
});

// ---------------------------------------------------------------------------
// Sidebar Query Management
// ---------------------------------------------------------------------------
test.describe('Query Editor Next: Sidebar Query Management', { tag: ['@panels', '@queryEditorNext'] }, () => {
  test('initial query card is visible and selected', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    const cardA = page.locator('[data-query-sidebar-card="A"]');
    await expect(cardA).toBeVisible();
    await expect(cardSelectControl(cardA)).toHaveAttribute('aria-pressed', 'true');
  });

  test('can add a new query via the sidebar', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await addQueryButton(page).click();

    await expect(page.locator('[data-query-sidebar-card="B"]')).toBeVisible();
  });

  test('can select different queries by clicking sidebar cards', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await addQueryButton(page).click();

    const cardA = page.locator('[data-query-sidebar-card="A"]');
    const cardB = page.locator('[data-query-sidebar-card="B"]');

    await clickSidebarCard(cardA);
    await expect(cardSelectControl(cardA)).toHaveAttribute('aria-pressed', 'true');
    await expect(cardSelectControl(cardB)).toHaveAttribute('aria-pressed', 'false');

    await clickSidebarCard(cardB);
    await expect(cardSelectControl(cardB)).toHaveAttribute('aria-pressed', 'true');
    await expect(cardSelectControl(cardA)).toHaveAttribute('aria-pressed', 'false');
  });

  test('can delete a query from the sidebar', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await addQueryButton(page).click();

    const cardB = page.locator('[data-query-sidebar-card="B"]');
    await expect(cardB).toBeVisible();

    await clickSidebarCard(cardB);
    await cardB.hover();
    const removeQueryButton = cardB.getByRole('button', { name: 'Remove Query' });
    await expect(removeQueryButton).toBeVisible();
    await removeQueryButton.click();
    await cardB.getByRole('button', { name: 'Confirm' }).click();

    await expect(cardB).toBeHidden();
    await expect(page.locator('[data-query-sidebar-card="A"]')).toBeVisible();
  });

  test('can hide and show a query', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    const cardA = page.locator('[data-query-sidebar-card="A"]');
    await cardA.hover();
    const hideQueryButton = cardA.getByRole('button', { name: 'Hide Query' });
    await expect(hideQueryButton).toBeVisible();
    await hideQueryButton.click();

    const hiddenIndicator = cardA.locator('[data-testid="icon-eye-slash"]').first();
    await expect(hiddenIndicator).toBeVisible();

    await cardA.hover();
    const showQueryButton = cardA.getByRole('button', { name: 'Show Query' });
    await expect(showQueryButton).toBeVisible();
    await showQueryButton.click();
    await expect(hiddenIndicator).toBeHidden();
  });

  test('can rename a query via the content header', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await page.getByRole('button', { name: 'Edit query name' }).click();

    const nameInput = page.getByTestId('query-name-input');
    await expect(nameInput).toBeVisible();

    await nameInput.fill('MyQuery');
    await nameInput.press('Enter');

    await expect(page.locator('[data-query-sidebar-card="MyQuery"]')).toBeVisible();
    await expect(page.locator('[data-query-sidebar-card="A"]')).toHaveCount(0);
  });
});

// ---------------------------------------------------------------------------
// Datasource Switching
// ---------------------------------------------------------------------------
test.describe('Query Editor Next: Datasource Switching', { tag: ['@panels', '@queryEditorNext'] }, () => {
  test('switching datasource updates query editor content', async ({ gotoDashboardPage, selectors, page }) => {
    const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    const testDataScenarioSelect = await ensureTestDataDatasource(dashboardPage, page, selectors);

    await switchDatasource(dashboardPage, page, selectors, 'gdev-prometheus');

    await expect(testDataScenarioSelect).toBeHidden();
    await expect(
      page.getByTestId(selectors.components.DataSource.Prometheus.queryEditor.builder.metricSelect)
    ).toBeVisible();
  });

  test('queries and expressions survive datasource switching', async ({ gotoDashboardPage, selectors, page }) => {
    const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });
    await ensureTestDataDatasource(dashboardPage, page, selectors);

    await moreAddOptionsButton(page).click();
    await page.getByRole('menuitem', { name: 'Add expression' }).click();
    await page.getByRole('button', { name: 'Math', exact: true }).click();

    await expect(page.locator('[data-query-sidebar-card="A"]')).toBeVisible();
    await expect(page.locator('[data-query-sidebar-card="B"]')).toBeVisible();

    await switchDatasource(dashboardPage, page, selectors, 'gdev-prometheus');
    await expect(page.locator('[data-query-sidebar-card="A"]')).toBeVisible();
    await expect(page.locator('[data-query-sidebar-card="B"]')).toBeVisible();

    await switchDatasource(dashboardPage, page, selectors, 'gdev-testdata');
    await expect(page.getByRole('combobox', { name: 'Scenario' })).toBeVisible();
    await expect(page.locator('[data-query-sidebar-card="A"]')).toBeVisible();
    await expect(page.locator('[data-query-sidebar-card="B"]')).toBeVisible();
  });
});

// ---------------------------------------------------------------------------
// Transformations
// ---------------------------------------------------------------------------
test.describe('Query Editor Next: Transformations', { tag: ['@panels', '@queryEditorNext'] }, () => {
  async function openTransformationPicker(page: Page, selectors: E2ESelectorGroups) {
    await addTransformationButton(page).click();

    const searchInput = page.getByTestId(selectors.components.Transforms.searchInput);
    await expect(searchInput).toBeVisible();
    return searchInput;
  }

  test('can add a transformation via the sidebar', async ({ gotoDashboardPage, selectors, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    const searchInput = await openTransformationPicker(page, selectors);
    await searchInput.fill('Reduce');
    await page.getByTestId(selectors.components.TransformTab.newTransform('Reduce')).click();

    await expect(page.getByTestId(selectors.components.TransformTab.transformationEditor('Reduce'))).toBeVisible();
  });

  test('selecting a transformation card renders its editor', async ({ gotoDashboardPage, selectors, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    const searchInput = await openTransformationPicker(page, selectors);
    await searchInput.fill('Reduce');
    await page.getByTestId(selectors.components.TransformTab.newTransform('Reduce')).click();

    // Switch away and back to prove card selection drives editor state.
    await clickSidebarCard(page.locator('[data-query-sidebar-card="A"]'));
    const reduceCard = page.locator('[data-query-sidebar-card]').filter({ hasText: 'Reduce' }).first();
    await clickSidebarCard(reduceCard);
    await expect(cardSelectControl(reduceCard)).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByTestId(selectors.components.TransformTab.transformationEditor('Reduce'))).toBeVisible();
  });

  test('can delete a transformation from the sidebar', async ({ gotoDashboardPage, selectors, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    const searchInput = await openTransformationPicker(page, selectors);
    await searchInput.fill('Reduce');
    await page.getByTestId(selectors.components.TransformTab.newTransform('Reduce')).click();

    await expect(page.getByTestId(selectors.components.TransformTab.transformationEditor('Reduce'))).toBeVisible();

    const transformCard = page.locator('[data-query-sidebar-card]').filter({ hasText: 'Reduce' });
    await transformCard.hover();
    const removeTransformationButton = transformCard.getByRole('button', { name: 'Remove Transformation' });
    await expect(removeTransformationButton).toBeVisible();
    await removeTransformationButton.click();

    // Transformations require delete confirmation
    await transformCard.getByRole('button', { name: 'Confirm' }).click();

    await expect(page.getByTestId(selectors.components.TransformTab.transformationEditor('Reduce'))).toBeHidden();
  });
});

// ---------------------------------------------------------------------------
// Expression Flows
// ---------------------------------------------------------------------------
test.describe('Query Editor Next: Expression Flows', { tag: ['@panels', '@queryEditorNext'] }, () => {
  test('expression type picker shows all types', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await moreAddOptionsButton(page).click();
    await page.getByRole('menuitem', { name: 'Add expression' }).click();

    // Card.Heading renders as a <button>, not an <h*> element
    await expect(page.getByRole('button', { name: 'Math', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Reduce', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Resample', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Threshold', exact: true })).toBeVisible();

    await page.getByRole('button', { name: 'Math', exact: true }).click();
    await expect(page.locator('[data-query-sidebar-card="B"]')).toBeVisible();
  });

  test('can add a Reduce expression and see its editor', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await moreAddOptionsButton(page).click();
    await page.getByRole('menuitem', { name: 'Add expression' }).click();
    await page.getByRole('button', { name: 'Reduce', exact: true }).click();

    await expect(page.getByText('Function', { exact: true })).toBeVisible();
  });

  test('SQL expression type is available with sqlExpressions toggle', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await moreAddOptionsButton(page).click();
    await page.getByRole('menuitem', { name: 'Add expression' }).click();

    await expect(page.getByRole('button', { name: 'SQL', exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'SQL', exact: true }).click();

    await expect(page.getByTestId('sql-expression-editor')).toBeVisible({ timeout: 15_000 });
  });
});

// ---------------------------------------------------------------------------
// Query State Preservation
// ---------------------------------------------------------------------------
test.describe('Query Editor Next: Query State Preservation', { tag: ['@panels', '@queryEditorNext'] }, () => {
  // Regression cover for https://github.com/grafana/grafana/pull/117785. Each SQL Expression's
  // Monaco onChange fires synchronously as the user types; if QueryEditorRenderer's handleChange
  // routes those updates by the currently selected refId instead of the originating query's
  // refId, a late onChange from the unmounting editor clobbers the newly selected query.
  test("switching between SQL expressions preserves each expression's content", async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    async function addSqlExpression() {
      await moreAddOptionsButton(page).click();
      await page.getByRole('menuitem', { name: 'Add expression' }).click();
      await page.getByRole('button', { name: 'SQL', exact: true }).click();
      await expect(page.getByTestId('sql-expression-editor')).toBeVisible({ timeout: 15_000 });
    }

    const fillActiveSqlEditor = (text: string) =>
      page.getByTestId('sql-expression-editor').locator('.monaco-editor textarea').fill(text);

    await addSqlExpression();
    await fillActiveSqlEditor('SELECT 1 FROM A');

    await addSqlExpression();
    await fillActiveSqlEditor('SELECT 2 FROM A');

    const cardB = page.locator('[data-query-sidebar-card="B"]');
    const cardC = page.locator('[data-query-sidebar-card="C"]');

    await clickSidebarCard(cardB);
    await expect(cardSelectControl(cardB)).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByText('SELECT 1 FROM A')).toBeVisible();

    await clickSidebarCard(cardC);
    await expect(cardSelectControl(cardC)).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByText('SELECT 2 FROM A')).toBeVisible();

    await clickSidebarCard(cardB);
    await expect(page.getByText('SELECT 1 FROM A')).toBeVisible();
  });

  // Regression cover for https://github.com/grafana/grafana/issues/122956. Prometheus' Monaco
  // query field only commits its value via onBlur; @hello-pangea/dnd's capture-phase mousedown
  // preventDefault suppresses the native focus transfer, so without the imperative blur in
  // SidebarCard.handleMouseDown the editor unmounts with pending edits unflushed.
  test('preserves pending Prometheus query edits when switching cards without blurring', async ({
    gotoDashboardPage,
    selectors,
    page,
  }) => {
    const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await switchDatasource(dashboardPage, page, selectors, 'gdev-prometheus');
    await page.getByRole('radio', { name: 'Code' }).click();

    const monacoTextarea = page.locator('.monaco-editor textarea').first();
    await expect(monacoTextarea).toBeVisible({ timeout: 15_000 });

    await addQueryButton(page).click();
    await expect(page.locator('[data-query-sidebar-card="B"]')).toBeVisible();

    const cardA = page.locator('[data-query-sidebar-card="A"]');
    const cardB = page.locator('[data-query-sidebar-card="B"]');

    await clickSidebarCard(cardA);
    await expect(cardSelectControl(cardA)).toHaveAttribute('aria-pressed', 'true');

    const queryText = 'up{job="grafana"}';
    await monacoTextarea.fill(queryText);

    // Switch straight to B without clicking outside the editor first. The editor is still
    // focused at this point, so this is the exact path that previously lost edits. The
    // `delay` separates mousedown from mouseup so Monaco's `setTimeout(0)`-deferred blur
    // can fire before React unmounts the editor — matching a real human click.
    await clickSidebarCard(cardB, { delay: 50 });
    await expect(cardSelectControl(cardB)).toHaveAttribute('aria-pressed', 'true');

    await clickSidebarCard(cardA);
    await expect(cardSelectControl(cardA)).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByText(queryText)).toBeVisible();
  });
});

// ---------------------------------------------------------------------------
// Query Options
// ---------------------------------------------------------------------------
test.describe('Query Editor Next: Query Options', { tag: ['@panels', '@queryEditorNext'] }, () => {
  test('can open the query options sidebar from the footer', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await page.getByRole('button', { name: 'Query options', exact: true }).click();

    await expect(page.getByRole('spinbutton', { name: 'Max data points' })).toBeVisible();
    await expect(page.getByRole('textbox', { name: 'Min interval' })).toBeVisible();
  });

  test('keeps Query options clear of the panel options at a narrow width', async ({
    gotoDashboardPage,
    page,
    selectors,
  }) => {
    await page.setViewportSize({ width: 900, height: 900 });
    await page.emulateMedia({ reducedMotion: 'reduce' });
    const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID });
    await page.getByRole('heading', { name: 'Random walk series', exact: true }).hover();
    await page.keyboard.press('e');

    const optionsPaneHeader = dashboardPage.getByGrafanaSelector(selectors.components.PanelEditor.OptionsPane.header);
    await expect(optionsPaneHeader).toBeVisible();

    // The outer split is last: its separator sits between the query editor and the panel options.
    const optionsHandle = page.getByRole('separator', { name: 'Pane resize widget', includeHidden: true }).last();
    await expect(optionsHandle).toBeVisible();
    await page.getByRole('button', { name: /Query Options/i }).click();

    const sidebar = page.getByRole('region', { name: 'Query options' });
    await expect(sidebar).toBeVisible();
    await expect
      .poll(async () => {
        const [sidebarBox, handleBox] = await Promise.all([sidebar.boundingBox(), optionsHandle.boundingBox()]);
        return sidebarBox && handleBox ? sidebarBox.x + sidebarBox.width - handleBox.x : Infinity;
      })
      .toBeLessThanOrEqual(0);
  });

  test('can edit max data points', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await page.getByRole('button', { name: /^Max data points/ }).click();

    const maxDataPointsInput = page.getByRole('spinbutton', { name: 'Max data points' });
    await expect(maxDataPointsInput).toBeVisible();

    await maxDataPointsInput.fill('500');
    await maxDataPointsInput.press('Tab');

    await expect(page.getByRole('button', { name: 'Max data points 500' })).toBeVisible();
  });

  test('can set relative time override', async ({ gotoDashboardPage, page }) => {
    await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await page.getByRole('button', { name: /^Relative time/ }).click();

    const relativeTimeInput = page.getByRole('textbox', { name: 'Relative time' });
    await expect(relativeTimeInput).toBeVisible();

    await relativeTimeInput.fill('1h');
    await relativeTimeInput.press('Tab');

    await expect(page.getByRole('button', { name: 'Relative time 1h' })).toBeVisible();
  });

  test('clicking outside closes the query options sidebar', async ({ gotoDashboardPage, page, selectors }) => {
    const dashboardPage = await gotoDashboardPage({ uid: DASHBOARD_UID, queryParams: editPanelUrl() });

    await page.getByRole('button', { name: 'Query options', exact: true }).click();
    const maxDataPointsInput = page.getByRole('spinbutton', { name: 'Max data points' });
    await expect(maxDataPointsInput).toBeVisible();

    // Click the viz panel — a stable target outside the sidebar — to trigger the outside-click close.
    await dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.content).click({ force: true });
    await expect(maxDataPointsInput).toBeHidden();
  });
});
