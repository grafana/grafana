/**
 * Command infrastructure types and permission checks.
 *
 * Provides the MutationCommand interface used by every command file,
 * plus the MutationContext passed to handlers and reusable permission checks.
 */

import type * as z from 'zod/mini';

import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { isDashboardNewLayoutsEnabled } from 'app/features/dashboard/api/utils';

import type { DashboardScene } from '../../scene/DashboardScene';
import { isMobileEditDeprecated } from '../../utils/mobileEditDeprecation';
import type { MutationResult } from '../types';

/** The `actor` recorded on undo entries the mutation API creates, and the `trigger` of its undo/redo interactions. */
export const MUTATION_API_ACTOR = 'mutation-api';

/** The scene a command operates on. Defaults to DashboardScene so a dashboard command names no type parameter. */
export interface MutationContext<TScene = DashboardScene> {
  scene: TScene;
}

export type PermissionCheckResult = { allowed: true } | { allowed: false; error: string };

type PermissionCheck<TScene = DashboardScene> = (scene: TScene) => PermissionCheckResult;

/**
 * A complete mutation command: schema, handler, permission, and metadata.
 *
 * Each command file exports a single MutationCommand. A registry collects the commands for one
 * resource and SceneMutationClient iterates over them generically.
 *
 * `TScene` is what lets one client serve two document types: a command is only ever dispatched by a
 * client holding the scene it was typed for, so a dashboard handler cannot be handed a notebook. A
 * command that reads nothing off the scene (CREATE_NOTEBOOK_SPEC) types it `unknown`, which, parameters
 * being contravariant, makes it assignable to both registries.
 */
export interface MutationCommand<T = unknown, TScene = DashboardScene> {
  /** Command name -- must be UPPER_CASE. Used as the MutationType value. */
  name: string;
  /** Human-readable description. */
  description: string;
  /** Zod schema for runtime payload validation. Single source of truth. */
  payloadSchema: z.ZodMiniType<T>;
  /** Permission check run before execution. Must be a pure predicate (no side effects). */
  permission: PermissionCheck<TScene>;
  /**
   * When true, the command only reads state: the payload is passed through as-is and no forceRender
   * follows.
   *
   * Two effects on one flag, deliberately: a write payload is deep-cloned (Zod hands back frozen or
   * shared default objects that downstream code mutates in place) and a write is followed by a
   * re-render. They coincide for every command that changes the open scene. CREATE_NOTEBOOK_SPEC is the
   * one that does not, needing the clone but changing nothing here, and pays a spare forceRender for it.
   */
  readOnly?: boolean;
  /** The handler function. */
  handler: (payload: T, context: MutationContext<TScene>) => Promise<MutationResult>;
}

export interface LazyMutationCommand<TScene = DashboardScene> {
  name: string;
  /** Mirrors the loaded command so guards can inspect it without loading its implementation. */
  readOnly?: boolean;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any -- payload types vary by lazily loaded command
  load: () => Promise<MutationCommand<any, TScene>>;
}

/**
 * Requires edit permissions on the dashboard (pure check, no side effects).
 */
export function requiresEdit(scene: DashboardScene): PermissionCheckResult {
  if (!scene.canEditDashboard()) {
    return {
      allowed: false,
      error: 'Cannot edit dashboard: insufficient permissions or dashboard is a snapshot',
    };
  }
  if (isMobileEditDeprecated()) {
    return {
      allowed: false,
      error:
        'Dashboard editing is not available on small screens. Tell the user to switch to a larger screen ' +
        '(tablet or desktop) to build or edit dashboards, and do not retry this action.',
    };
  }
  return { allowed: true };
}

/**
 * No permission requirements -- read-only operations.
 */
export function readOnly(_scene: DashboardScene): PermissionCheckResult {
  return { allowed: true };
}

/**
 * Requires the dashboardNewLayouts feature toggle AND edit permissions.
 * Used by all layout mutation commands (row/tab CRUD, panel movement).
 */
export function requiresNewDashboardLayouts(scene: DashboardScene): PermissionCheckResult {
  if (!isDashboardNewLayoutsEnabled()) {
    return {
      allowed: false,
      error: 'Layout management requires the "dashboardNewLayouts" feature toggle to be enabled.',
    };
  }
  return requiresEdit(scene);
}

/**
 * Requires the dashboardNewLayouts feature toggle (read-only).
 * Used by GET_LAYOUT and other read-only layout commands.
 */
export function requiresNewDashboardLayoutsReadOnly(_scene: DashboardScene): PermissionCheckResult {
  if (!isDashboardNewLayoutsEnabled()) {
    return {
      allowed: false,
      error: 'Layout management requires the "dashboardNewLayouts" feature toggle to be enabled.',
    };
  }
  return { allowed: true };
}

/**
 * Enter edit mode or apply the Assistant presentation to the current edit session.
 * Call this at the top of any command handler that modifies the dashboard.
 */
export function enterEditModeIfNeeded(scene: DashboardScene): void {
  scene.onEnterEditMode('assistant');
  // New-layout mutations only run while the sidebar is active, and it may not be mounted here.
  // Independent of edit mode: addElement-based undo/redo tracking needs this regardless.
  scene.activateSidebar();
}

const GLOBAL_DASHBOARD_VARIABLES_DISABLED =
  'Cross-dashboard variables require the grafana.dashboardGlobalVariables feature toggle to be enabled.';

function isGlobalDashboardVariablesEnabled(): boolean {
  return getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaDashboardGlobalVariables, true);
}

/** Requires the global-dashboard-variables feature toggle (read-only). */
export function requiresGlobalDashboardVariablesReadOnly(_scene: DashboardScene): PermissionCheckResult {
  if (!isGlobalDashboardVariablesEnabled()) {
    return { allowed: false, error: GLOBAL_DASHBOARD_VARIABLES_DISABLED };
  }
  return { allowed: true };
}

/**
 * Requires the global-dashboard-variables feature toggle, edit permissions, and
 * a dashboard that is not a locked managed resource. The selection is an annotation of the managed
 * resource itself, so it stays locked here as it does in the sidebar, even though spec edits are allowed.
 */
export function requiresGlobalDashboardVariables(scene: DashboardScene): PermissionCheckResult {
  if (!isGlobalDashboardVariablesEnabled()) {
    return { allowed: false, error: GLOBAL_DASHBOARD_VARIABLES_DISABLED };
  }
  if (scene.managedResourceCannotBeEdited()) {
    return {
      allowed: false,
      error: 'Cannot edit cross-dashboard variables: dashboard is a managed resource',
    };
  }
  return requiresEdit(scene);
}
