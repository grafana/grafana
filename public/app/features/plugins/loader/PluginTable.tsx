import { lazy, Suspense, type ComponentProps } from 'react';

import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { Table } from '@grafana/ui';

const TableNG = lazy(() =>
  import('app/features/table/TableNGWithInspector').then(({ TableNGWithInspector }) => ({
    default: TableNGWithInspector,
  }))
);

export function PluginTable(props: ComponentProps<typeof Table>) {
  const client = getFeatureFlagClient();
  const enabled = client.getBooleanValue(FlagKeys.GrafanaDeprecationsV14, false);
  const tableRefreshEnabled = client.getBooleanValue(FlagKeys.TableRefresh, false);

  // TableNG calculates footers from field configuration and has no variable interpolation prop.
  if (!enabled || props.footerOptions || props.footerValues || props.replaceVariables || props.getActions) {
    return <Table {...props} />;
  }

  if (props.data.fields.some((field) => field.config.custom?.footer?.reducers?.length)) {
    return <Table {...props} />;
  }

  return (
    <div style={{ width: props.width, height: props.height }}>
      <Suspense fallback={null}>
        <TableNG {...props} tableRefreshEnabled={tableRefreshEnabled} />
      </Suspense>
    </div>
  );
}
