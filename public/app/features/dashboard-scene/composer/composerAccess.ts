import { isDashboardNewLayoutsEnabled } from 'app/features/dashboard/api/utils';

import type { DashboardScene } from '../scene/DashboardScene';
import { dashboardComposerEnabled, isComposerMode } from '../scene/dashboardModes';

import { type ComposerEnterCheck } from './types';

/**
 * Whether Composer can start on `scene`. Kept free of scene imports so the restricted API can answer
 * synchronously without loading the session module.
 */
export function canEnterComposer(scene: DashboardScene | null): ComposerEnterCheck {
  if (!scene?.isActive) {
    return { ok: false, reason: 'no_document' };
  }
  const { uid, meta, planning, editPanel, editview, viewPanel, editable } = scene.state;
  // v1 covers saved dashboards in the plain dashboard view only.
  if (
    !dashboardComposerEnabled() ||
    !uid ||
    meta.isSnapshot ||
    planning ||
    editPanel ||
    editview ||
    viewPanel ||
    isComposerMode(scene.state) ||
    scene.getComposerSession() !== undefined
  ) {
    return { ok: false, reason: 'unsupported' };
  }
  if (!canStillEdit(scene) || !editable) {
    return { ok: false, reason: 'no_permission' };
  }
  return { ok: true };
}

/**
 * Like manual edits, Composer changes the local scene, so a managed dashboard that cannot be edited is not
 * excluded: the save drawer keeps those changes from being saved over it, and only a copy can keep them.
 */
export function canStillEdit(scene: DashboardScene): boolean {
  return isDashboardNewLayoutsEnabled() && scene.canEditDashboard();
}
