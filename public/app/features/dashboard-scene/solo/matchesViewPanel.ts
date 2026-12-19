import { type VizPanel } from '@grafana/scenes';

/** Whether `panel` is the one a panel view `keyPath` names: by its path id, or by an old numeric panel id. */
export function matchesViewPanel(panel: VizPanel, keyPath: string): boolean {
  return (/^\d+$/.test(keyPath) && `panel-${keyPath}` === panel.state.key) || keyPath === panel.getPathId();
}
