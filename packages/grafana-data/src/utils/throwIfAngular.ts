import { type PanelPlugin } from '../panel/PanelPlugin';
import { type PluginMeta } from '../types/plugin';

/** @deprecated The plugin loader refuses Angular plugins, so Grafana no longer calls this. Will be removed in Grafana 14. */
export function throwIfAngular(module?: System.Module): void;
/** @deprecated The plugin loader refuses Angular plugins, so Grafana no longer calls this. Will be removed in Grafana 14. */
export function throwIfAngular(panel?: PanelPlugin): void;
/** @deprecated The plugin loader refuses Angular plugins, so Grafana no longer calls this. Will be removed in Grafana 14. */
export function throwIfAngular(plugin?: PluginMeta): void;
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export function throwIfAngular(data?: any): void {
  const isAngularPlugin = data?.angular?.detected ?? data?.angularDetected ?? false;
  const isAngularPanel = data?.angularPanelCtrl ?? false;
  const isAngularModule = data.PanelCtrl ?? data?.ConfigCtrl ?? false;
  if (isAngularPlugin || isAngularPanel || isAngularModule) {
    throw new Error('Angular plugins are not supported');
  }
}
