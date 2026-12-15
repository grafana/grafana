import { lazy, Suspense, type ComponentProps } from 'react';

import { useFlagTablePluginTableNG, useFlagTableRefresh } from '@grafana/runtime/internal';
import { Table } from '@grafana/ui';

const TableNG = lazy(() => import('@grafana/ui/unstable').then(({ TableNG }) => ({ default: TableNG })));

export function PluginTable(props: ComponentProps<typeof Table>) {
  const enabled = useFlagTablePluginTableNG();
  const tableRefreshEnabled = useFlagTableRefresh();

  // TableNG calculates footers from field configuration and has no variable interpolation prop.
  if (!enabled || props.footerOptions || props.footerValues || props.replaceVariables) {
    return <Table {...props} />;
  }

  return (
    <div style={{ width: props.width, height: props.height, maxHeight: props.maxHeight }}>
      <Suspense fallback={null}>
        <TableNG {...props} tableRefreshEnabled={tableRefreshEnabled} />
      </Suspense>
    </div>
  );
}
