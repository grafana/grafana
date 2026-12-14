import testV2DashWithRepeats from '../dashboards/V2DashWithRepeats.json';
import testV2DashWithRowRepeats from '../dashboards/V2DashWithRowRepeats.json';

import { expect, test } from './fixtures';
import {
  expectDashboardChangesToContain,
  expectNoUnsavedChanges,
  expectRepeatedPanelTitlesToBe,
  flows,
  dragAndDrop,
  getPanelBox,
} from './helpers';
import { type Controls, type PanelEditor, type Panels, type Sidebar } from './page-objects';

const REPEAT_TITLE_BASE = 'repeat - ';
const NEW_TITLE_BASE = 'edited rep - ';
const REPEAT_OPTIONS = [1, 2, 3, 4];
const getTitleInRepeatRow = (rowIndex: number, panelIndex: number) =>
  `repeated-row-${rowIndex}-repeated-panel-${panelIndex}`;
const REPEATED_TITLES = REPEAT_OPTIONS.map((option) => `${REPEAT_TITLE_BASE}${option}`);
const LAYOUT_TITLES = [...REPEATED_TITLES, 'New panel', 'Right panel'];

const testV2DashWithRepeatsAndUniqueTitles = structuredClone(testV2DashWithRepeats);
testV2DashWithRepeatsAndUniqueTitles.spec.elements['panel-3'].spec.title = 'Right panel';

type PanelBox = Awaited<ReturnType<typeof getPanelBox>>;

test.use({
  viewport: { width: 1920, height: 1080 },
});

test.describe(
  'Repeats - Dashboard custom grid',
  {
    tag: ['@dashboards'],
  },
  () => {
    test.describe('Enable and disable', () => {
      test('can enable repeats', async ({ selectors, page, controls, sidebar, panels }) => {
        await flows.dashboards.importTestDashboard(page, selectors, 'Custom grid repeats - add repeats');

        await controls.enterEditMode();

        await panels.selectByIndex(0);
        await panels.openSettingsByIndex(0);
        await sidebar.panelOptions.setTitle(`${REPEAT_TITLE_BASE}$c1`);
        await sidebar.panelOptions.repeatOptions.repeatByVariable('c1');

        await expectRepeatedPanelTitlesToBe(panels, REPEAT_TITLE_BASE, REPEAT_OPTIONS);

        await flows.dashboards.saveDashboard(page, controls);

        await expectRepeatedPanelTitlesToBe(panels, REPEAT_TITLE_BASE, REPEAT_OPTIONS);
      });

      test('can remove repeats', async ({ selectors, page, controls, sidebar, panels }) => {
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - remove repeats',
          JSON.stringify(testV2DashWithRepeats)
        );

        // verify 6 panels are present (4 repeats and 2 normal)
        await expect(panels.getHeaders()).toHaveCount(6);

        await controls.enterEditMode();

        await panels.selectByTitle(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`);
        await panels.openSettings(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`);
        await sidebar.panelOptions.repeatOptions.disableRepeatByVariable();

        await expect(panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.join(' + ')}`)).toBeVisible();

        // verify only 3 panels are present
        await expect(panels.getHeaders()).toHaveCount(3);

        await flows.dashboards.saveDashboard(page, controls);

        await expect(panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.join(' + ')}`)).toBeVisible();

        await expect(panels.getHeaders()).toHaveCount(3);
      });
    });

    test.describe('Repeat direction and max per row', () => {
      test('can set repeat direction to vertical', async ({ selectors, page, controls, sidebar, panels }) => {
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - vertical direction',
          JSON.stringify(testV2DashWithRepeats)
        );

        await controls.enterEditMode();

        await panels.selectByTitle(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`);
        await panels.openSettings(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`);
        await sidebar.panelOptions.repeatOptions.setRepeatDirection('Vertical');

        await expect(sidebar.panelOptions.repeatOptions.getMaxPerRowSelect()).toBeHidden();
        await expectRepeatedPanelsStackedVertically(panels, REPEAT_TITLE_BASE, REPEAT_OPTIONS);

        await flows.dashboards.saveDashboard(page, controls);

        await expectRepeatedPanelsStackedVertically(panels, REPEAT_TITLE_BASE, REPEAT_OPTIONS);
      });

      test('can set repeat direction to horizontal and change max per row', async ({
        selectors,
        page,
        controls,
        sidebar,
        panels,
      }) => {
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - horizontal max per row',
          JSON.stringify(testV2DashWithRepeats)
        );

        await controls.enterEditMode();

        await panels.selectByTitle(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`);
        await panels.openSettings(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`);
        await sidebar.panelOptions.repeatOptions.setRepeatDirection('Horizontal');

        await expect(sidebar.panelOptions.repeatOptions.getMaxPerRowSelect()).toBeVisible();
        await sidebar.panelOptions.repeatOptions.selectMaxPerRow(2);
        await expectRepeatedPanelsWrappedHorizontally(panels, REPEAT_TITLE_BASE, REPEAT_OPTIONS, 2);

        await flows.dashboards.saveDashboard(page, controls);

        await expectRepeatedPanelsWrappedHorizontally(panels, REPEAT_TITLE_BASE, REPEAT_OPTIONS, 2);
      });
    });

    test.describe('Update', () => {
      test('can update repeats with variable change', async ({ selectors, page, controls, panels }) => {
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - update on variable change',
          JSON.stringify(testV2DashWithRepeats)
        );

        await controls.variables.deselectOption('c1', `${REPEAT_OPTIONS.at(-1)}`);
        await page.locator('body').click({ position: { x: 0, y: 0 } }); // blur select

        // verify that repeats are present for first 3 values
        await expectRepeatedPanelTitlesToBe(panels, REPEAT_TITLE_BASE, REPEAT_OPTIONS.slice(0, -1));

        // verify there is no repeat with last value
        await expect(panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(-1)}`)).toBeHidden();
      });

      test('can update repeats in sidebar', async ({ selectors, page, controls, sidebar, panels }) => {
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - update through sidebar',
          JSON.stringify(testV2DashWithRepeats)
        );

        await controls.enterEditMode();

        // select first/original repeat panel to activate sidebar
        await panels.selectByTitle(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`);
        await panels.openSettings(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`);

        await sidebar.panelOptions.setTitle(`${NEW_TITLE_BASE}$c1`);

        await expectRepeatedPanelTitlesToBe(panels, NEW_TITLE_BASE, REPEAT_OPTIONS);

        await flows.dashboards.saveDashboard(page, controls);

        await expectRepeatedPanelTitlesToBe(panels, NEW_TITLE_BASE, REPEAT_OPTIONS);
      });

      test('can update repeats in panel editor', async ({
        dashboardPage,
        selectors,
        page,
        components,
        controls,
        panelEditor,
        panels,
        canvas,
      }) => {
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - update through panel editor',
          JSON.stringify(testV2DashWithRepeats)
        );

        await controls.enterEditMode();

        // selecting last repeat
        await panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(-1)}`).hover();
        await page.keyboard.press('e');

        // verifying that panel editor loaded
        await expect(
          dashboardPage.getByGrafanaSelector(selectors.components.PanelEditor.General.content)
        ).toBeVisible();

        // verify original repeat panel is loaded
        await expect(panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`)).toBeVisible();

        await panelEditor.options.setTitle(`${NEW_TITLE_BASE}$c1`);

        // playwright too fast, verifying JSON diff that changes landed
        await expectDashboardChangesToContain(dashboardPage, page, selectors, NEW_TITLE_BASE);

        // verify panel title change in panel editor UI
        await expect(panels.getPanel(`${NEW_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`)).toBeVisible();

        await controls.goBackToDashboard();

        await expect(canvas.getContainer()).toBeVisible(); // verifying that dashboard loaded

        await expectRepeatedPanelTitlesToBe(panels, NEW_TITLE_BASE, REPEAT_OPTIONS);

        await flows.dashboards.saveDashboard(page, controls);

        await expectRepeatedPanelTitlesToBe(panels, NEW_TITLE_BASE, REPEAT_OPTIONS);
      });

      test('can update repeats in panel editor when loaded directly', async ({
        dashboardPage,
        selectors,
        page,
        components,
        controls,
        panelEditor,
        panels,
        canvas,
      }) => {
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - update through directly loaded panel editor',
          JSON.stringify(testV2DashWithRepeats)
        );

        // loading directly into panel editor
        await page.goto(`${page.url()}&editPanel=1`);

        // verifying that panel editor loaded
        await expect(
          dashboardPage.getByGrafanaSelector(selectors.components.PanelEditor.General.content)
        ).toBeVisible();

        await expect(panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`)).toBeVisible();

        await panelEditor.options.setTitle(`${NEW_TITLE_BASE}$c1`);

        // playwright too fast, verifying JSON diff that changes landed
        await expectDashboardChangesToContain(dashboardPage, page, selectors, NEW_TITLE_BASE);

        await expect(panels.getPanel(`${NEW_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`)).toBeVisible();

        await controls.goBackToDashboard();

        await expect(canvas.getContainer()).toBeVisible(); // verifying that dashboard loaded

        await expectRepeatedPanelTitlesToBe(panels, NEW_TITLE_BASE, REPEAT_OPTIONS);

        await flows.dashboards.saveDashboard(page, controls);

        await expectRepeatedPanelTitlesToBe(panels, NEW_TITLE_BASE, REPEAT_OPTIONS);
      });
    });

    test.describe('Move', () => {
      test('can move repeated panels', async ({ selectors, page, controls, panels }) => {
        // drag, undo/redo, then save and reload
        test.slow();
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - move repeated panels',
          JSON.stringify(testV2DashWithRepeats)
        );

        await controls.enterEditMode();
        const repeatedTitles = REPEAT_OPTIONS.map((option) => `${REPEAT_TITLE_BASE}${option}`);
        const initialOrder = [...repeatedTitles, 'New panel', 'New panel'];
        await expect(panels.getHeaders()).toHaveText(initialOrder);

        const repeatedPanel = `${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`;
        await dragAndDrop(
          page,
          `panel "${repeatedPanel}"`,
          panels.getHeader(repeatedPanel),
          'panel "New panel"',
          panels.getHeader('New panel')
        );

        // verify move by panel title order
        const movedOrder = ['New panel', 'New panel', ...repeatedTitles];
        await expect(panels.getHeaders()).toHaveText(movedOrder);

        // verify move by panel position
        let repeatedPanelBox = await getPanelBox(panels, `${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`);
        let normalPanelBox = await getPanelBox(panels, 'New panel');
        expect(normalPanelBox.y).toBeLessThan(repeatedPanelBox.y);

        await controls.undo();
        await expect(panels.getHeaders()).toHaveText(initialOrder);
        await controls.redo();
        await expect(panels.getHeaders()).toHaveText(movedOrder);

        await flows.dashboards.saveDashboard(page, controls);

        repeatedPanelBox = await getPanelBox(panels, `${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`);
        normalPanelBox = await getPanelBox(panels, 'New panel');

        expect(normalPanelBox.y).toBeLessThan(repeatedPanelBox.y);
        await expect(panels.getHeaders()).toHaveText(movedOrder);

        await controls.enterEditMode();
        await expectNoUnsavedChanges(controls);
      });
    });

    test.describe('Undo and redo of panel editor changes', () => {
      test.use({ viewport: { width: 1920, height: 2160 } });

      test('can undo and redo a repeat direction change', async ({
        selectors,
        page,
        controls,
        sidebar,
        panelEditor,
        panels,
      }) => {
        test.slow();
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - undo repeat direction',
          JSON.stringify(testV2DashWithRepeatsAndUniqueTitles)
        );
        await controls.enterEditMode();
        const original = await getSettledPanelBoxes(panels, LAYOUT_TITLES);

        await openPanelEditor(panels, sidebar, panelEditor, REPEATED_TITLES[0]);
        await panelEditor.options.repeatOptions.setRepeatDirection('Vertical');
        await goBackWithPanelChanges(controls, panelEditor);

        await expectRepeatedPanelsStackedVertically(panels, REPEAT_TITLE_BASE, REPEAT_OPTIONS);
        const edited = await getSettledPanelBoxes(panels, LAYOUT_TITLES);
        expect(edited.at(-1)!.y).toBeGreaterThan(original.at(-1)!.y);

        await expectUndoAndRedoToRestore(controls, panels, LAYOUT_TITLES, original, edited);

        await flows.dashboards.saveDashboard(page, controls);
        await controls.enterEditMode();
        await expectPanelBoxes(panels, LAYOUT_TITLES, edited);
      });

      test('can undo and redo a max per row change', async ({
        selectors,
        page,
        controls,
        sidebar,
        panelEditor,
        panels,
      }) => {
        test.slow();
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - undo max per row',
          JSON.stringify(testV2DashWithRepeatsAndUniqueTitles)
        );
        await controls.enterEditMode();
        const original = await getSettledPanelBoxes(panels, LAYOUT_TITLES);

        await openPanelEditor(panels, sidebar, panelEditor, REPEATED_TITLES[0]);
        await panelEditor.options.repeatOptions.selectMaxPerRow(2);
        await goBackWithPanelChanges(controls, panelEditor);

        await expectRepeatedPanelsWrappedHorizontally(panels, REPEAT_TITLE_BASE, REPEAT_OPTIONS, 2);
        const edited = await getSettledPanelBoxes(panels, LAYOUT_TITLES);
        expect(edited.at(-1)!.y).toBeGreaterThan(original.at(-1)!.y);

        await expectUndoAndRedoToRestore(controls, panels, LAYOUT_TITLES, original, edited);

        await flows.dashboards.saveDashboard(page, controls);
        await controls.enterEditMode();
        await expectPanelBoxes(panels, LAYOUT_TITLES, edited);
      });

      test('can undo and redo a repeat added in the panel editor', async ({
        selectors,
        page,
        controls,
        sidebar,
        panelEditor,
        panels,
      }) => {
        test.slow();
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - undo new repeat',
          JSON.stringify(testV2DashWithRepeatsAndUniqueTitles)
        );
        await controls.enterEditMode();
        const original = await getSettledPanelBoxes(panels, LAYOUT_TITLES);

        await openPanelEditor(panels, sidebar, panelEditor, 'New panel');
        await panelEditor.options.repeatOptions.repeatByVariable('c1');
        await goBackWithPanelChanges(controls, panelEditor);

        await expect(panels.getPanels('New panel')).toHaveCount(REPEAT_OPTIONS.length);
        const edited = await getSettledPanelBoxes(panels, LAYOUT_TITLES);
        expect(edited.at(-1)!.y).toBeGreaterThan(original.at(-1)!.y);

        await expectUndoAndRedoToRestore(controls, panels, LAYOUT_TITLES, original, edited);

        await flows.dashboards.saveDashboard(page, controls);
        await controls.enterEditMode();
        await expectPanelBoxes(panels, LAYOUT_TITLES, edited);
      });

      test('can discard a repeat direction change', async ({
        selectors,
        page,
        controls,
        sidebar,
        panelEditor,
        panels,
      }) => {
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - discard repeat direction',
          JSON.stringify(testV2DashWithRepeatsAndUniqueTitles)
        );
        await controls.enterEditMode();
        const original = await getSettledPanelBoxes(panels, LAYOUT_TITLES);

        await openPanelEditor(panels, sidebar, panelEditor, REPEATED_TITLES[0]);
        await panelEditor.options.repeatOptions.setRepeatDirection('Vertical');
        await panelEditor.options.toggleTransparentBackground();
        await expect(controls.getDiscardButton()).toBeEnabled();
        await controls.discardPanelChanges();

        await expect(panelEditor.getContainer()).toBeHidden();
        await expectPanelBoxes(panels, LAYOUT_TITLES, original);
      });
    });

    test.describe('View', () => {
      test('can view repeated panel', async ({ selectors, page, panels }) => {
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - view repeated panels',
          JSON.stringify(testV2DashWithRepeats)
        );

        await panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(-1)}`).hover();
        await page.keyboard.press('v');

        await expect(panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`)).toBeHidden();
        await expect(panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(-1)}`)).toBeVisible();

        const repeatedPanelUrl = page.url();

        await page.keyboard.press('Escape');

        await panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`).hover();
        await page.keyboard.press('v');

        await expect(panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(-1)}`)).toBeHidden();
        await expect(panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(0)}`)).toBeVisible();

        // load view panel directly
        await page.goto(repeatedPanelUrl);

        await expect(panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(-1)}`)).toBeVisible();
      });

      test('can view embedded repeated panel', async ({ selectors, page, panels }) => {
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - view embedded repeated panel',
          JSON.stringify(testV2DashWithRepeats)
        );

        await panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(-1)}`).hover();
        await page.keyboard.press('p+e');

        await flows.navigation.goToEmbeddedPanel(page);

        await expect(panels.getPanel(`${REPEAT_TITLE_BASE}${REPEAT_OPTIONS.at(-1)}`)).toBeVisible();
      });

      test('can view repeated panel in a repeated row', async ({ selectors, page, panels }) => {
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - view repeated panel in a repeated row',
          JSON.stringify(testV2DashWithRowRepeats)
        );

        // make sure the repeated panel is present in multiple rows
        await expect(panels.getPanel(getTitleInRepeatRow(1, 1))).toBeVisible();
        await expect(panels.getPanel(getTitleInRepeatRow(2, 2))).toBeVisible();

        await panels.getPanel(getTitleInRepeatRow(1, 1)).hover();

        await page.keyboard.press('v');

        await expect(panels.getPanel(getTitleInRepeatRow(2, 2))).not.toBeVisible();
        await expect(panels.getPanel(getTitleInRepeatRow(1, 1))).toBeVisible();

        const repeatedPanelUrl = page.url();

        await page.keyboard.press('Escape');

        // load view panel directly
        await page.goto(repeatedPanelUrl);

        await expect(panels.getPanel(getTitleInRepeatRow(1, 1))).toBeVisible();
        await expect(panels.getPanel(getTitleInRepeatRow(2, 2))).not.toBeVisible();
      });

      test('can view embedded panel in a repeated row', async ({ selectors, page, panels }) => {
        await flows.dashboards.importTestDashboard(
          page,
          selectors,
          'Custom grid repeats - view embedded repeated panel in a repeated row',
          JSON.stringify(testV2DashWithRowRepeats)
        );

        await panels.getPanel(getTitleInRepeatRow(1, 1)).hover();
        await page.keyboard.press('p+e');

        await flows.navigation.goToEmbeddedPanel(page);

        await expect(panels.getPanel(getTitleInRepeatRow(1, 1))).toBeVisible();
        await expect(panels.getPanel(getTitleInRepeatRow(2, 2))).not.toBeVisible();
      });
    });
  }
);

async function expectRepeatedPanelsStackedVertically(
  panels: Panels,
  titleBase: string,
  values: Array<string | number>
) {
  await expect(async () => {
    let previousBox: { x: number; y: number } | null = null;

    for (const value of values) {
      const box = await getPanelBox(panels, `${titleBase}${value}`);

      if (previousBox) {
        expect(box.y, `Panel ${value} should be below the previous repeat`).toBeGreaterThan(previousBox.y);
        expect(box.x, `Panel ${value} should be left-aligned with the previous repeat`).toBe(previousBox.x);
      }

      previousBox = box;
    }
  }).toPass();
}

async function expectRepeatedPanelsWrappedHorizontally(
  panels: Panels,
  titleBase: string,
  values: Array<string | number>,
  maxPerRow: number
) {
  await expect(async () => {
    const boxes = [];

    for (const value of values) {
      boxes.push(await getPanelBox(panels, `${titleBase}${value}`));
    }

    for (let i = 0; i < boxes.length; i++) {
      const row = Math.floor(i / maxPerRow);
      const col = i % maxPerRow;
      const firstInRow = boxes[row * maxPerRow];

      if (col === 0 && row > 0) {
        expect(boxes[i].y, `Panel at index ${i} should start a new row`).toBeGreaterThan(boxes[i - maxPerRow].y);
        expect(boxes[i].x, `Panel at index ${i} should align with the first column`).toBe(boxes[0].x);
      } else if (col > 0) {
        expect(boxes[i].y, `Panel at index ${i} should share a row with the previous panel`).toBe(firstInRow.y);
        expect(boxes[i].x, `Panel at index ${i} should be to the right of the previous panel`).toBeGreaterThan(
          boxes[i - 1].x
        );
      }
    }
  }).toPass();
}

async function openPanelEditor(panels: Panels, sidebar: Sidebar, panelEditor: PanelEditor, panelTitle: string) {
  await panels.selectByTitle(panelTitle);
  await panels.openSettings(panelTitle);
  await sidebar.panelOptions.editVisualization();
  await expect(panelEditor.getContainer()).toBeVisible();
}

async function goBackWithPanelChanges(controls: Controls, panelEditor: PanelEditor) {
  await panelEditor.options.toggleTransparentBackground();
  await expect(controls.getDiscardButton()).toBeEnabled();
  await controls.goBackToDashboard();
}

async function getPanelBoxes(panels: Panels, titles: string[]) {
  return Promise.all(titles.map((title) => getPanelBox(panels, title)));
}

async function getSettledPanelBoxes(panels: Panels, titles: string[]) {
  let boxes: PanelBox[] = [];
  await expect(async () => {
    const previous = boxes;
    boxes = await getPanelBoxes(panels, titles);
    expect(boxes).toEqual(previous);
  }).toPass();
  return boxes;
}

async function expectPanelBoxes(panels: Panels, titles: string[], expected: PanelBox[]) {
  await expect(async () => {
    expect(await getPanelBoxes(panels, titles)).toEqual(expected);
  }).toPass();
}

async function expectUndoAndRedoToRestore(
  controls: Controls,
  panels: Panels,
  titles: string[],
  original: PanelBox[],
  edited: PanelBox[]
) {
  for (let cycle = 0; cycle < 2; cycle++) {
    await controls.undo();
    await expectPanelBoxes(panels, titles, original);
    await controls.redo();
    await expectPanelBoxes(panels, titles, edited);
  }
}
