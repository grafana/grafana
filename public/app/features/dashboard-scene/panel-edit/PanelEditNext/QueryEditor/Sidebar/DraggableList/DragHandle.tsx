import { css, cx } from '@emotion/css';
import { createContext, useContext } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Icon, useStyles2 } from '@grafana/ui';
import { getFocusStyles } from '@grafana/ui/internal';

export const DRAG_HANDLE_ATTR = 'data-draggable-list-handle';

interface DragHandleContextValue {
  /** Id of the library's hidden element holding the keyboard drag instructions. */
  describedBy: string;
  itemLabel: string;
}

export const DragHandleContext = createContext<DragHandleContextValue | null>(null);

/**
 * Keyboard entry point for reordering the surrounding `DraggableList` item. Renders nothing
 * outside a draggable item or while dragging is disabled.
 */
export function DragHandle({ className }: { className?: string }) {
  const context = useContext(DragHandleContext);
  const styles = useStyles2(getStyles);

  if (!context) {
    return null;
  }

  return (
    // A div rather than a native <button>: @hello-pangea/dnd won't start a drag from a <button>.
    <div
      role="button"
      tabIndex={0}
      className={cx(styles.handle, className)}
      aria-label={t('query-editor-next.sidebar.drag-handle-label', 'Reorder {{item}}', { item: context.itemLabel })}
      aria-describedby={context.describedBy}
      {...{ [DRAG_HANDLE_ATTR]: '' }}
    >
      <Icon name="draggabledots" size="sm" />
    </div>
  );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    // A small icon plus padding is 22px; WCAG 2.5.8 needs 24px targets.
    handle: css({
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'center',
      minWidth: theme.spacing(3),
      minHeight: theme.spacing(3),
      padding: theme.spacing(0.5),
      borderRadius: theme.shape.radius.default,
      color: theme.colors.text.secondary,
      cursor: 'grab',
      '&:hover': {
        color: theme.colors.text.primary,
      },
      '&:focus-visible': getFocusStyles(theme),
      '[data-is-dragging] &': {
        color: theme.colors.text.primary,
        cursor: 'grabbing',
      },
    }),
  };
}
