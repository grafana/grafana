/**
 * Flags the suite pins on while they are on their way to GA. A spec that sets its own `openFeature` replaces the
 * config's, so it must spread these into its flags to keep them.
 */
export const PINNED_FLAGS = {
  'grafana.panelActionsPopover': true,
  'grafana.dashboardSidebarExplicitOpen': true,
};
