import { type DashboardPage, type E2ESelectorGroups } from '@grafana/plugin-e2e';

type PanelAction = 'Edit visualization (e)' | 'Expand (v)' | 'Restore size (v)';

/** Rests the pointer on the panel's header, which opens its panel actions popover, and returns the popover */
async function openPanelActionsPopover(dashboardPage: DashboardPage, selectors: E2ESelectorGroups, panelTitle: string) {
  const header = dashboardPage.getByGrafanaSelector(selectors.components.Panels.Panel.title(panelTitle));
  await header.scrollIntoViewIfNeeded();
  await header.hover();
  return dashboardPage.ctx.page.getByRole('toolbar', { name: 'Panel actions' });
}

/** Opens the panel actions popover and clicks one of its buttons */
export async function clickPanelAction(
  dashboardPage: DashboardPage,
  selectors: E2ESelectorGroups,
  panelTitle: string,
  action: PanelAction
) {
  const popover = await openPanelActionsPopover(dashboardPage, selectors, panelTitle);
  await popover.getByRole('button', { name: action, exact: true }).click();
}

/** Opens the panel actions popover and its "More actions" menu, which holds the panel menu items */
export async function openPanelMoreActions(
  dashboardPage: DashboardPage,
  selectors: E2ESelectorGroups,
  panelTitle: string
) {
  const popover = await openPanelActionsPopover(dashboardPage, selectors, panelTitle);
  await popover.getByRole('button', { name: 'More actions', exact: true }).click();
}
