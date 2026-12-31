import { type ComponentProps } from 'react';

import { useFlagTableRefresh } from '@grafana/runtime/internal';

import { TableNGWithInspector } from './TableNGWithInspector';

export type CommonTableNGProps = Omit<
  ComponentProps<typeof TableNGWithInspector>,
  | 'tableRefreshEnabled'
  | 'contentAwareWidthsEnabled'
  | 'jsonSyntaxHighlightingEnabled'
  | 'autoDetectJsonEnabled'
  | 'rangeFiltersEnabled'
  | 'timeZone'
> & { timeZone: string };

/**
 * Wraps `TableNG` with the feature-toggle-driven props common to every caller. `useCommonTableProps`
 * covers full panels (it also maps `TableOptions`/`FieldConfigSource` into TableNG props), but a
 * caller with no real panel options — like the Inspect Data tab's raw-frame preview — has nothing to
 * feed it. This reads just the flags and needs nothing else.
 */
export function CommonTableNG(props: CommonTableNGProps) {
  const tableRefreshEnabled = useFlagTableRefresh();

  // Every refresh feature is gated by table.refresh now; TableNG defaults the rest from it.
  return <TableNGWithInspector {...props} tableRefreshEnabled={tableRefreshEnabled} />;
}
