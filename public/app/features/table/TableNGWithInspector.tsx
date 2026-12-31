import { type ComponentProps, useMemo, useState } from 'react';

import { TableCellInspector } from '@grafana/ui';
import { type TableCellInspection, TableNG } from '@grafana/ui/unstable';

type TableNGWithInspectorProps = Omit<ComponentProps<typeof TableNG>, 'onInspectCell'>;

export function TableNGWithInspector(props: TableNGWithInspectorProps) {
  const [cell, setCell] = useState<TableCellInspection | null>(null);
  const table = useMemo(() => <TableNG {...props} onInspectCell={setCell} />, [props]);

  return (
    <>
      {table}
      {cell && <TableCellInspector {...cell} onDismiss={() => setCell(null)} />}
    </>
  );
}
