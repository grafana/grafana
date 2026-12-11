import { type PanelMenuItem } from '@grafana/data';
import { type SceneComponentProps, VizPanelMenu } from '@grafana/scenes';
import { MenuLabelTooltipContext } from '@grafana/ui/internal';

export type DashboardPanelMenuItem = PanelMenuItem & { showLabelTooltipOnOverflow?: boolean };

export class DashboardPanelMenu extends VizPanelMenu {
  static Component = DashboardPanelMenuRenderer;
}

function DashboardPanelMenuRenderer({ model }: SceneComponentProps<VizPanelMenu>) {
  const { items = [] } = model.useState();
  const tooltipActions = new Set(
    items.flatMap((item: DashboardPanelMenuItem) =>
      item.showLabelTooltipOnOverflow && item.onClick ? [item.onClick] : []
    )
  );

  return (
    <MenuLabelTooltipContext.Provider value={tooltipActions}>
      <VizPanelMenu.Component model={model} />
    </MenuLabelTooltipContext.Provider>
  );
}
