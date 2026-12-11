import { type DashboardMode } from '../scene/dashboardModes';

export type DashboardModeTrigger =
  | 'picker'
  | 'shortcut'
  | 'panel_menu'
  | 'panel_actions_popover'
  | 'manual_change'
  | 'assistant'
  | 'navigation'
  | 'composer'
  | 'restore';

/** `exited`: left edit mode without discarding. `abandoned`: navigated away or closed the tab while editing. */
export type DashboardEditPeriodOutcome = 'saved' | 'saved_as_copy' | 'discarded' | 'exited' | 'abandoned';

export type DashboardEditActors = 'none' | 'manual' | 'assistant' | 'mixed';

export interface DashboardEditSessionTracking {
  edit_session_id: string;
  edit_source: 'user' | 'assistant';
  mode: DashboardMode;
  had_manual_changes: boolean;
  had_assistant_changes: boolean;
  had_unattributed_changes: boolean;
  edit_actors: DashboardEditActors;
  elapsed_ms: number;
  /** Original action executions during the period; undo/redo do not change these counts. */
  manual_edits: Array<{ action: string; count: number }>;
  ai_edits: Array<{ action: string; count: number }>;
  /** A Composer session was open at some point in the period, so a save or discard can be read as Composer's. */
  composer_used: boolean;
}

export function getEditActors(manual: boolean, assistant: boolean): DashboardEditActors {
  if (manual && assistant) {
    return 'mixed';
  }
  if (manual) {
    return 'manual';
  }
  return assistant ? 'assistant' : 'none';
}
