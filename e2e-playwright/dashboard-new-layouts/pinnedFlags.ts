/**
 * Flags pinned on for the specs that depend on them while they are on their way to GA.
 * A spec passes them with `test.use({ openFeature: { flags: PINNED_FLAGS } })`, or spreads them into its own `openFeature` flags.
 */
export const PINNED_FLAGS = {
  'grafana.panelActionsPopover': true,
  'grafana.dashboardSidebarExplicitOpen': true,
};
