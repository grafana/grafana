import { type SceneObject } from '@grafana/scenes';

import { RowItem } from '../../scene/layout-rows/RowItem';
import { TabItem } from '../../scene/layout-tabs/TabItem';
import { DashboardStateChangedEvent } from '../../sidebar/events';

export function refreshRepeaters(source: SceneObject, destination?: SceneObject) {
  // An inactive tab has no repeater subscription. Clear cached copies so the next mount rebuilds them.
  // History probes replay actions without the sidebar event. Notify each repeater locally.
  const sourcePath = new Set<SceneObject>();
  for (let item: SceneObject | undefined = source; item; item = item.parent) {
    sourcePath.add(item);
    refresh(item);
  }

  for (let item: SceneObject | undefined = destination; item && !sourcePath.has(item); item = item.parent) {
    refresh(item);
  }
}

function refresh(item: SceneObject) {
  if (!(item instanceof RowItem || item instanceof TabItem) || !item.state.repeatByVariable) {
    return;
  }
  invalidateCopies(item);
  item.publishEvent(new DashboardStateChangedEvent({ source: item }), false);
}

function invalidateCopies(item: SceneObject) {
  if (item instanceof RowItem && item.state.repeatedRows) {
    item.setState({ repeatedRows: undefined });
  } else if (item instanceof TabItem && item.state.repeatedTabs) {
    item.setState({ repeatedTabs: undefined });
  }
}
