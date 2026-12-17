import { edit } from '../actions/utils/edit';
import { type DashboardEditActionEventPayload } from '../sidebar/events';

import { dashboardModesEnabled, isComposerMode } from './dashboardModes';
import { isDashboardScene, isFullDashboardEditing } from './types/dashboard';

/** Only a real change should start an edit session or disturb existing undo/redo history. */
export function applyQuickEdit(action: DashboardEditActionEventPayload | undefined) {
  if (!action) {
    return;
  }

  const dashboard = action.source.getRoot();
  if (!isDashboardScene(dashboard) || dashboard.state.planning || isComposerMode(dashboard.state)) {
    return;
  }

  if (!isFullDashboardEditing(dashboard.state)) {
    if (!dashboard.state.editable || !dashboard.canEditDashboard()) {
      return;
    }
    const entered = dashboardModesEnabled()
      ? dashboard.setDashboardMode('edit', 'manual_change')
      : dashboard.onEnterEditMode('user', 'manual_change');
    if (!entered) {
      return;
    }
  }

  // The sidebar handles edit events even when its UI isn't mounted.
  dashboard.activateSidebar();
  edit(action);
}
