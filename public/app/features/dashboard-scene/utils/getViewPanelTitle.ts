import { type SceneObject } from '@grafana/scenes';

import { isDashboardSceneLike } from '../scene/types/dashboard';

import { findVizPanelByKey } from './findVizPanel';

/**
 * Interpolated title of the panel the dashboard on screen shows in view panel mode; `undefined` when dashboard `uid`
 * is not on screen, views no panel, or the panel has no title. Reads the global scene context, like
 * `isActiveDashboardV2`, so the page history can record it without importing the dashboard scene.
 */
export function getViewPanelTitle(uid: string): string | undefined {
  const scene: SceneObject | undefined = window.__grafanaSceneContext;
  const root = scene?.getRoot();
  if (!isDashboardSceneLike(root) || root.state.uid !== uid || !root.state.viewPanel) {
    return undefined;
  }
  const panel = findVizPanelByKey(root, root.state.viewPanel);
  return panel?.interpolate(panel.state.title, undefined, 'text') || undefined;
}
