import { type PanelPlugin } from '../panel/PanelPlugin';

export function throwIfAngular(module?: System.Module): void;
export function throwIfAngular(panel?: PanelPlugin): void;
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export function throwIfAngular(data?: any): void {
  const isAngularPanel = data?.angularPanelCtrl ?? false;
  const isAngularModule = data?.PanelCtrl ?? data?.ConfigCtrl ?? false;
  if (isAngularPanel || isAngularModule) {
    throw new Error('Angular plugins are not supported');
  }
}
