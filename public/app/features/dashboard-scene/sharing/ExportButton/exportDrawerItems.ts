import type { IconName } from '@grafana/ui';

import type { DashboardScene } from '../../scene/DashboardScene';

export interface ExportDrawerMenuItem {
  shareId: string;
  testId?: string;
  label: string;
  description?: string;
  icon: IconName;
  renderCondition: boolean;
  onClick: (d: DashboardScene) => void;
}

// Lives apart from ExportMenu so that registering items does not load the menu and everything it imports.
export const customShareDrawerItem: ExportDrawerMenuItem[] = [];

export function addDashboardExportDrawerItem(item: ExportDrawerMenuItem) {
  customShareDrawerItem.push(item);
}
