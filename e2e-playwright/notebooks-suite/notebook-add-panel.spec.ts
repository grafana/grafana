import { type APIRequestContext, type Locator, type Page, type Request } from '@playwright/test';

import { test, expect } from '@grafana/plugin-e2e';

// The `namespace` fixture is per-test and cannot be used in afterAll - hardcoded to match
// custom.ini's stack_id, the same way the dashboard-restore specs do.
const NAMESPACE = 'stacks-12345';
const NOTEBOOKS_API = `/apis/dashboard.grafana.app/v2beta1/namespaces/${NAMESPACE}/notebooks`;

const SUFFIX = Date.now().toString(36);

/** Pulls the uid out of the success toast's "Open notebook" link, whatever query string it carries. */
function extractNotebookUid(href: string | null): string | undefined {
  return href?.match(/\/notebooks\/([^/?]+)/)?.[1];
}

/**
 * The toast + link only prove the modal reported success, not that the panel itself survived the
 * write - a regression that silently dropped it would still show the same toast. Fetches the
 * notebook back from the API and asserts it actually persisted exactly one real panel element
 * with at least one query, rather than an empty or missing one.
 */
async function expectPersistedPanels(request: APIRequestContext, uid: string, count: number): Promise<void> {
  const response = await request.get(`${NOTEBOOKS_API}/${uid}`);
  expect(response.ok()).toBeTruthy();
  const spec = (await response.json()).spec;
  const elements = Object.values(spec.elements ?? {}) as Array<{
    kind: string;
    spec?: { data?: { spec?: { queries?: unknown[] } } };
  }>;

  const panels = elements.filter((element) => element.kind === 'Panel');
  expect(panels).toHaveLength(count);
  for (const panel of panels) {
    expect(panel.spec?.data?.spec?.queries?.length ?? 0).toBeGreaterThan(0);
  }
}

async function expectStaleShortcutToOpenPicker(page: Page, shortcut: Locator) {
  await expect(shortcut).toBeVisible();
  const attemptedDestinations: string[] = [];
  const recordAttempt = (request: Request) => {
    const path = new URL(request.url()).pathname;
    if (path.startsWith(`${NOTEBOOKS_API}/`)) {
      attemptedDestinations.push(path);
    }
  };
  // Change the stored shortcut after the menu is visible and before its handler runs.
  await page.evaluate(() => {
    const key = Object.keys(localStorage).find((key) => key.startsWith('grafana.notebooks.recentAdd.'));
    if (!key) {
      throw new Error('No recent notebook was set by the picker');
    }
    const recorded = localStorage.getItem(key)!;
    const changeDestination = () => {
      localStorage.setItem(key, JSON.stringify({ uid: 'other-notebook', title: 'Another notebook', at: Date.now() }));
    };
    // Run on the same click to model a change that arrives before the menu can update.
    window.addEventListener('click', changeDestination, { capture: true, once: true });
    window.addEventListener('quick-add-test-restore', () => localStorage.setItem(key, recorded), { once: true });
  });
  page.on('request', recordAttempt);
  try {
    await shortcut.click();
    const picker = page.getByRole('dialog', { name: 'Add panel to notebook' });
    await expect(picker).toBeVisible();
    expect(attemptedDestinations).not.toContain(`${NOTEBOOKS_API}/other-notebook`);
  } finally {
    page.off('request', recordAttempt);
    await page.evaluate(() => window.dispatchEvent(new Event('quick-add-test-restore')));
  }
  const picker = page.getByRole('dialog', { name: 'Add panel to notebook' });
  await page.keyboard.press('Escape');
  await expect(picker).toBeHidden();
}

async function expectStableQuickAddLabel(page: Page, shortcut: Locator, title: string) {
  const tooltip = page.getByRole('tooltip').filter({ hasText: `Add to last notebook: ${title}` });
  const menu = page.getByRole('menu');
  const picker = menu.getByRole('menuitem', { name: 'Add to new or existing notebook…', exact: true });
  await expect(picker).toBeVisible();
  await expect(shortcut).toBeVisible();
  const rowHeight = () => shortcut.evaluate((item) => item.offsetHeight);
  const initialHeight = await rowHeight();
  expect(initialHeight).toBe(await picker.evaluate((item) => item.offsetHeight));

  await shortcut.hover();
  await expect(tooltip).toBeVisible();
  expect(await rowHeight()).toBe(initialHeight);

  await picker.hover();
  await expect(tooltip).toBeHidden();
  await page.keyboard.press('Home');
  const itemCount = await menu.getByRole('menuitem').count();
  for (
    let index = 0;
    index < itemCount && !(await shortcut.evaluate((item) => item === document.activeElement));
    index++
  ) {
    await page.keyboard.press('ArrowDown');
  }
  await expect(shortcut).toBeFocused();
  await expect(tooltip).toBeVisible();
  expect(await rowHeight()).toBe(initialHeight);
}

test.describe('Add panel to notebook from Explore', () => {
  let createdUid: string | undefined;

  test.afterAll(async ({ request }) => {
    if (createdUid) {
      await request.delete(`${NOTEBOOKS_API}/${createdUid}`);
    }
  });

  test('captures from Explore and quick adds only to the notebook shown', async ({
    page,
    dashboardPage,
    selectors,
    request,
  }) => {
    test.slow();
    const notebookTitle = `Explore incident investigation across staging clusters and regional checkout services ${SUFFIX}`;

    const datasource = 'PD8C576611E62080A'; // gdev-testdata
    const params = new URLSearchParams({
      schemaVersion: '1',
      panes: JSON.stringify({
        left: {
          datasource,
          queries: [{ refId: 'A', datasource: { uid: datasource, type: 'grafana-testdata-datasource' } }],
          range: { from: 'now-6h', to: 'now' },
        },
      }),
    });
    await page.goto(`/explore?${params}`);

    const scenarioSelectContainer = dashboardPage.getByGrafanaSelector(
      selectors.components.DataSource.TestData.QueryTab.scenarioSelectContainer
    );
    await expect(scenarioSelectContainer).toBeVisible();
    await scenarioSelectContainer.locator('input[id*="test-data-scenario-select-"]').click();
    await page.getByText('CSV Metric Values').click();
    await dashboardPage.getByGrafanaSelector(selectors.components.RefreshPicker.runButtonV2).click();

    // With notebooks enabled there's more than one "Add to X" extension, so this is a dropdown
    // rather than a single standalone button.
    await page.getByTestId(selectors.pages.Explore.toolbar.addTo).click();
    await page.getByTestId(selectors.pages.Explore.toolbar.add('Add to new or existing notebook…')).click();

    // "New notebook" is the modal's default tab.
    await page.getByRole('textbox', { name: /Notebook name/ }).fill(notebookTitle);
    await page.getByRole('button', { name: 'Add to notebook', exact: true }).click();

    // Success closes the modal and leaves a toast with a link, rather than navigating away.
    const openLink = page.getByRole('link', { name: 'Open notebook' });
    await expect(openLink).toBeVisible();
    await expect(openLink).toHaveAttribute('href', /[?&]edit=true(?:&|$)/);
    createdUid = extractNotebookUid(await openLink.getAttribute('href'));
    expect(createdUid).toBeTruthy();

    await expectPersistedPanels(request, createdUid!, 1);
    await expect(openLink).toHaveAttribute('href', /[?&]source=explore(?:&|$)/);
    await page.reload();
    const openAddMenu = () => page.getByTestId(selectors.pages.Explore.toolbar.addTo).click();
    const shortcut = page.getByRole('menuitem', { name: `Add to last notebook: ${notebookTitle}` });
    await openAddMenu();
    await expectStableQuickAddLabel(page, shortcut, notebookTitle);
    const addMenuWidth = await page.getByRole('menu').evaluate((menu) => menu.getBoundingClientRect().width);
    expect(addMenuWidth).toBeLessThanOrEqual(260);
    await expectStaleShortcutToOpenPicker(page, shortcut);
    await expectPersistedPanels(request, createdUid!, 1);
    await openAddMenu();
    await shortcut.click();
    await expect(openLink).toHaveAttribute('href', new RegExp(`/notebooks/${createdUid}\\?edit=true&source=explore`));
    await expectPersistedPanels(request, createdUid!, 2);

    const deleted = await request.delete(`${NOTEBOOKS_API}/${createdUid}`);
    expect(deleted.ok()).toBeTruthy();
    createdUid = undefined;
    await openAddMenu();
    await shortcut.click();
    await expect(page.getByRole('dialog', { name: 'Add panel to notebook' })).toBeVisible();
  });
});

test.describe('Add panel to notebook from a dashboard panel', () => {
  let createdUid: string | undefined;

  test.afterAll(async ({ request }) => {
    if (createdUid) {
      await request.delete(`${NOTEBOOKS_API}/${createdUid}`);
    }
  });

  test('captures from a dashboard and quick adds only to the notebook shown', async ({
    gotoDashboardPage,
    page,
    selectors,
    request,
  }) => {
    test.slow();
    const notebookTitle = `Dashboard incident investigation across staging clusters and regional checkout services ${SUFFIX}`;

    // Left in view mode deliberately: "Add to notebook" writes to the notebook, not the
    // dashboard, so it's not gated on edit mode - this is the regression that gate would catch.
    // A real timeseries panel with actual queries, not a text panel - every panel on the "tall
    // dashboard" fixture other specs use for panel-menu tests is a text panel, which is a poor
    // target for asserting a query survived the add-to-notebook round trip.
    const dashboardPage = await gotoDashboardPage({ uid: 'gdev-view-panel-tests' });

    const panelTitle = 'Time series panel';
    const panel = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.title(panelTitle));
    const openPanelMenu = async () => {
      await panel.hover();
      await dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.menu(panelTitle)).click();
    };
    await openPanelMenu();
    await dashboardPage
      .getByGrafanaSelector(selectors.components.Panels.Panel.menuItems('Add to new or existing notebook…'))
      .click();

    await page.getByRole('textbox', { name: /Notebook name/ }).fill(notebookTitle);
    await page.getByRole('button', { name: 'Add to notebook', exact: true }).click();

    const openLink = page.getByRole('link', { name: 'Open notebook' });
    await expect(openLink).toBeVisible();
    await expect(openLink).toHaveAttribute('href', /[?&]edit=true(?:&|$)/);
    createdUid = extractNotebookUid(await openLink.getAttribute('href'));
    expect(createdUid).toBeTruthy();

    await expectPersistedPanels(request, createdUid!, 1);
    await page.reload();
    const shortcut = page.getByRole('menuitem', { name: `Add to last notebook: ${notebookTitle}` });
    await openPanelMenu();
    await expectStableQuickAddLabel(page, shortcut, notebookTitle);
    await expectStaleShortcutToOpenPicker(page, shortcut);
    await expectPersistedPanels(request, createdUid!, 1);
    await openPanelMenu();
    await shortcut.click();
    await expect(openLink).toHaveAttribute(
      'href',
      new RegExp(`/notebooks/${createdUid}\\?edit=true&source=dashboard_panel`)
    );
    await expectPersistedPanels(request, createdUid!, 2);

    const deleted = await request.delete(`${NOTEBOOKS_API}/${createdUid}`);
    expect(deleted.ok()).toBeTruthy();
    createdUid = undefined;
    await openPanelMenu();
    await shortcut.click();
    await expect(page.getByRole('dialog', { name: 'Add panel to notebook' })).toBeVisible();
  });
});
