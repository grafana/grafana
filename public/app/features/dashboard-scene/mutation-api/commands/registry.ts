/**
 * Dashboard Command Registry
 *
 * The commands that exist on a dashboard. DashboardMutationClient hands this to the dispatcher, which
 * iterates over it generically.
 */

import { addAnnotationCommand } from './addAnnotation';
import { addPanelCommand } from './addPanel';
import { addRowCommand } from './addRow';
import { addTabCommand } from './addTab';
import { addVariableCommand } from './addVariable';
import { applySpecCommand } from './applySpec';
import { endPlanningCommand } from './endPlanning';
import { enterEditModeCommand } from './enterEditMode';
import { getDashboardInfoCommand } from './getDashboardInfo';
import { getLayoutCommand } from './getLayout';
import { getMetadataAnnotationsCommand } from './getMetadataAnnotations';
import { getPanelErrorsCommand } from './getPanelErrors';
import { getPlanCommand } from './getPlan';
import { getSpecCommand } from './getSpec';
import { endBatchCommand, getLastActionCommand, redoCommand, startBatchCommand, undoCommand } from './history';
import { listAnnotationsCommand } from './listAnnotations';
import { listPanelsCommand } from './listPanels';
import { listVariablesCommand } from './listVariables';
import { movePanelCommand } from './movePanel';
import { moveRowCommand } from './moveRow';
import { moveTabCommand } from './moveTab';
import { reloadFromServerCommand } from './reloadFromServer';
import { removeAnnotationCommand } from './removeAnnotation';
import { removePanelCommand } from './removePanel';
import { removeRowCommand } from './removeRow';
import { removeTabCommand } from './removeTab';
import { removeVariableCommand } from './removeVariable';
import { renderPlanCommand } from './renderPlan';
import type { MutationCommand } from './types';
import { updateAnnotationCommand } from './updateAnnotation';
import { updateDashboardSettingsCommand } from './updateDashboardSettings';
import { updateLayoutCommand } from './updateLayout';
import { updateMetadataAnnotationsCommand } from './updateMetadataAnnotations';
import { updatePanelCommand } from './updatePanel';
import { updatePlanCommand } from './updatePlan';
import { updateRowCommand } from './updateRow';
import { updateTabCommand } from './updateTab';
import { updateVariableCommand } from './updateVariable';

// eslint-disable-next-line @typescript-eslint/no-explicit-any -- each command is typed internally; the array is heterogeneous
export const DASHBOARD_COMMANDS: Array<MutationCommand<any>> = [
  addVariableCommand,
  removeVariableCommand,
  updateVariableCommand,
  listVariablesCommand,
  addAnnotationCommand,
  updateAnnotationCommand,
  removeAnnotationCommand,
  listAnnotationsCommand,
  enterEditModeCommand,
  getLayoutCommand,
  addRowCommand,
  removeRowCommand,
  updateRowCommand,
  moveRowCommand,
  addTabCommand,
  removeTabCommand,
  updateTabCommand,
  moveTabCommand,
  movePanelCommand,
  updateLayoutCommand,
  addPanelCommand,
  updatePanelCommand,
  removePanelCommand,
  listPanelsCommand,
  getPanelErrorsCommand,
  getDashboardInfoCommand,
  getMetadataAnnotationsCommand,
  updateMetadataAnnotationsCommand,
  updateDashboardSettingsCommand,
  getSpecCommand,
  applySpecCommand,
  startBatchCommand,
  endBatchCommand,
  getLastActionCommand,
  undoCommand,
  redoCommand,
  renderPlanCommand,
  endPlanningCommand,
  getPlanCommand,
  updatePlanCommand,
  reloadFromServerCommand,
];
