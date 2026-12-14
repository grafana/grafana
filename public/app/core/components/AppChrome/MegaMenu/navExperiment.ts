import { config, reportExperimentView } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';

/**
 * Instrumentation for the Configurable Nav A/B experiment (behind `grafana.customizableMegaMenu`).
 *
 * The assigned variant is cached in module scope so the KPI interactions (nav clicks, pin/unpin)
 * can be stamped with it without threading the value through `enrichWithInteractionTracking` (which
 * is recursive and called in several places). The exposure (denominator) event is fired once per
 * page load via {@link reportNavExperimentViewOnce}.
 */
const NAV_EXPERIMENT_ID = 'navCustomization';
const NAV_EXPERIMENT_GROUP = 'rollout';

export type NavExperimentVariant = 'treatment' | 'control';

let currentVariant: NavExperimentVariant | undefined;
let hasExposed = false;
const exposedFlags = new Set<string>();

// Cloud stacks run in a `stacks-<id>` namespace; the warehouse maps the stack to its Cloud org
function getStackId(): number | undefined {
  const match = /^stacks-(\d+)$/.exec(config.namespace);
  return match ? Number(match[1]) : undefined;
}

export function setNavExperimentVariant(variant: NavExperimentVariant) {
  currentVariant = variant;
}

/**
 * Extra properties stamped onto the mega menu interactions so they can be attributed to the nav
 * flags and the experiment variant. The in-stack org id the analytics backends attach is not the
 * Cloud org, so the stack id is stamped here for the warehouse to map to one.
 */
export function getNavExperimentPayload(): Record<string, unknown> {
  const client = getFeatureFlagClient();
  const stackId = getStackId();
  return {
    nav_info_arch_refresh: client.getBooleanValue(FlagKeys.GrafanaNavigationInfoArchRefresh, false),
    nav_admin_sub_nav: client.getBooleanValue(FlagKeys.GrafanaNavigationAdminSubNav, false),
    ...(stackId !== undefined ? { stack_id: stackId } : {}),
    ...(currentVariant ? { experiment_nav_customization: currentVariant } : {}),
  };
}

/**
 * Fire the exposure event once per page load. Guarded by a module-scope boolean so opening the menu
 * repeatedly doesn't re-emit it (which would inflate the denominator).
 */
export function reportNavExperimentViewOnce(variant: NavExperimentVariant) {
  if (hasExposed) {
    return;
  }
  hasExposed = true;
  reportExperimentView(NAV_EXPERIMENT_ID, NAV_EXPERIMENT_GROUP, variant);
}

/**
 * Fire an exposure event per nav flag, once per page load, so each flag has a denominator per arm.
 */
export function reportNavFlagExposuresOnce(flags: { infoArchRefresh: boolean; adminSubNav: boolean }) {
  const exposures = [
    ['navigationInfoArchRefresh', flags.infoArchRefresh],
    ['navigationAdminSubNav', flags.adminSubNav],
  ] as const;
  for (const [id, enabled] of exposures) {
    if (!exposedFlags.has(id)) {
      exposedFlags.add(id);
      reportExperimentView(id, NAV_EXPERIMENT_GROUP, enabled ? 'treatment' : 'control');
    }
  }
}
