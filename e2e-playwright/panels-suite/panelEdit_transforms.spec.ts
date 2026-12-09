import { test, expect } from '@grafana/plugin-e2e';

const SMOKE_DASHBOARD_UID = 'transforms-smoke';
const PANEL_MULTI_FIELD_TIME_SERIES = '1';
const PANEL_NO_TIME_FIELD = '2';

test.use({
  openFeature: { flags: { queryEditorNext: false } },
});

test.describe(
  'Panels test: Transformations',
  {
    tag: ['@panels'],
  },
  () => {
    test('Tests transformations editor', async ({ selectors, gotoDashboardPage }) => {
      const dashboardPage = await gotoDashboardPage({
        uid: 'TkZXxlNG3',
        queryParams: new URLSearchParams({ editPanel: '47' }),
      });

      await dashboardPage.getByGrafanaSelector(selectors.components.Tab.title('Transformations')).click();
      await dashboardPage.getByGrafanaSelector(selectors.components.Transforms.addTransformationButton).click();
      await dashboardPage.getByGrafanaSelector(selectors.components.TransformTab.newTransform('Reduce')).click();

      await expect(
        dashboardPage.getByGrafanaSelector(selectors.components.Transforms.Reduce.calculationsLabel)
      ).toBeVisible();
      await expect(dashboardPage.getByGrafanaSelector(selectors.components.Transforms.Reduce.modeLabel)).toBeVisible();
    });

    test('Tests case where transformations can be disabled and not clear out panel data', async ({
      selectors,
      gotoDashboardPage,
    }) => {
      const dashboardPage = await gotoDashboardPage({
        uid: 'TkZXxlNG3',
        queryParams: new URLSearchParams({ editPanel: '47' }),
      });

      await dashboardPage.getByGrafanaSelector(selectors.components.Tab.title('Transformations')).click();
      await dashboardPage.getByGrafanaSelector(selectors.components.Transforms.addTransformationButton).click();
      await dashboardPage.getByGrafanaSelector(selectors.components.TransformTab.newTransform('Reduce')).click();

      await dashboardPage.getByGrafanaSelector(selectors.components.Transforms.disableTransformationButton).click();
      await expect(
        dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.PanelDataErrorMessage)
      ).toBeHidden();
    });

    test('Group by editor mounts in the legacy panel edit flow', async ({ page, selectors, gotoDashboardPage }) => {
      const dashboardPage = await gotoDashboardPage({
        uid: SMOKE_DASHBOARD_UID,
        queryParams: new URLSearchParams({ editPanel: PANEL_MULTI_FIELD_TIME_SERIES }),
      });

      await dashboardPage.getByGrafanaSelector(selectors.components.Tab.title('Transformations')).click();
      await dashboardPage.getByGrafanaSelector(selectors.components.Transforms.addTransformationButton).click();
      // The empty state also shows a Group by card, so pick from the picker list.
      await page
        .getByRole('list', { name: 'Transformations' })
        .getByTestId(selectors.components.TransformTab.newTransform('Group by'))
        .click();

      const editor = dashboardPage.getByGrafanaSelector(
        selectors.components.TransformTab.transformationEditor('Group by')
      );
      await expect(editor).toBeVisible();
      await expect(editor.getByRole('alert', { name: 'An unexpected error happened' })).toBeHidden();
    });

    test('Merge series/tables stays applicable for a single-series input', async ({ selectors, gotoDashboardPage }) => {
      const dashboardPage = await gotoDashboardPage({
        uid: SMOKE_DASHBOARD_UID,
        queryParams: new URLSearchParams({ editPanel: PANEL_MULTI_FIELD_TIME_SERIES }),
      });

      await dashboardPage.getByGrafanaSelector(selectors.components.Tab.title('Transformations')).click();
      await dashboardPage.getByGrafanaSelector(selectors.components.Transforms.addTransformationButton).click();

      const card = dashboardPage.getByGrafanaSelector(
        selectors.components.TransformTab.newTransform('Merge series/tables')
      );
      await expect(card).toBeVisible();
      await expect(card.getByTestId(selectors.components.Transforms.applicabilityInfo)).toBeHidden();
    });

    test('Format time is flagged as not applicable in the legacy picker', async ({ selectors, gotoDashboardPage }) => {
      const dashboardPage = await gotoDashboardPage({
        uid: SMOKE_DASHBOARD_UID,
        queryParams: new URLSearchParams({ editPanel: PANEL_NO_TIME_FIELD }),
      });

      await dashboardPage.getByGrafanaSelector(selectors.components.Tab.title('Transformations')).click();
      await dashboardPage.getByGrafanaSelector(selectors.components.Transforms.addTransformationButton).click();

      const card = dashboardPage.getByGrafanaSelector(selectors.components.TransformTab.newTransform('Format time'));
      await expect(card).toBeVisible();

      const applicabilityInfo = card.getByTestId(selectors.components.Transforms.applicabilityInfo);
      await expect(applicabilityInfo).toBeVisible();
      await expect(applicabilityInfo).toHaveAttribute('aria-label', /requires a time field/);
      await expect(card.getByRole('button', { name: /^Format time/ })).toHaveAccessibleDescription(
        'Set the output format of a time field The Format time transformation requires a time field to work. No time field could be found.'
      );
    });
  }
);
