import { type Spec as DashboardV2Spec } from '../../../../packages/grafana-schema/src/schema/dashboard/v2';

import { autoGrid, dashboardSpec, elementRef, row, rowsLayout, textPanels } from './builders';

export function buildDashboardRowsWithCustomGridSpec(grafanaVersion: string): DashboardV2Spec {
  const elements = textPanels(grafanaVersion, ['A1', 'B1', 'B2', 'B3']);
  const customGridItem = (title: string, x: number, y: number, width: number) => ({
    kind: 'GridLayoutItem' as const,
    spec: { x, y, width, height: 8, element: elementRef(elements, title) },
  });

  return dashboardSpec(
    'Drag and drop: rows with a custom grid',
    elements,
    rowsLayout([
      row('Row A', autoGrid(elements, ['A1'])),
      row('Row B', {
        kind: 'GridLayout',
        spec: {
          items: [customGridItem('B1', 0, 0, 12), customGridItem('B2', 12, 0, 12), customGridItem('B3', 0, 8, 24)],
        },
      }),
    ])
  );
}
