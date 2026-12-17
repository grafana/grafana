/**
 * Pins the panel actions popover and explicit sidebar open to their previous behaviour for the specs that were
 * written for it, until those specs are updated. A spec passes them with
 * `test.use({ openFeature: { flags: PINNED_FLAGS } })`, or spreads them into its own `openFeature` flags.
 */
export const PINNED_FLAGS = {
  'grafana.panelActionsPopover': false,
  'grafana.dashboardSidebarExplicitOpen': false,
};
