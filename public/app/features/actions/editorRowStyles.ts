import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';

/**
 * Shared layout for the key/value style editors, so the add row and the existing rows line up in the same columns.
 * `extraColumnWidth` adds a fixed-width column (in theme spacing units) after the two flexible ones.
 */
export const getEditorRowStyles = (theme: GrafanaTheme2, extraColumnWidth?: number) => {
  const columns = ['minmax(0, 1fr)', 'minmax(0, 1fr)'];
  if (extraColumnWidth !== undefined) {
    columns.push(theme.spacing(extraColumnWidth));
  }
  columns.push('auto');

  return {
    row: css({
      display: 'grid',
      gridTemplateColumns: columns.join(' '),
      gap: theme.spacing(1),
      alignItems: 'end',
    }),
    listRow: css({
      alignItems: 'center',
    }),
    addButton: css({
      display: 'flex',
      alignItems: 'center',
      height: theme.spacing(theme.components.height.md),
    }),
  };
};
