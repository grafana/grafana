import { css, cx } from '@emotion/css';
import { useSyncExternalStore } from 'react';

import { type GrafanaTheme2, type IconName } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Icon, useStyles2 } from '@grafana/ui';
import { getFocusStyles } from '@grafana/ui/internal';

import { cellSummary, isHeadingCell } from '../NotebookSidebarContext';

import { type NotebookCellItem } from './NotebookCellItem';

interface Props {
  cell: NotebookCellItem;
  onToggle: () => void;
}

/**
 * One line standing in for a folded cell in the narrow sidebar: a type icon, the cell's first line,
 * and a chevron. The whole row is the button, so it opens from anywhere on it.
 */
export function NotebookFoldedRow({ cell, onToggle }: Props) {
  const styles = useStyles2(getStyles);
  const summary = useCellSummary(cell);
  const heading = isHeadingCell(cell);
  const label = summary || emptyLabel(cell);

  return (
    <button
      type="button"
      className={cx(styles.row, heading && styles.heading)}
      onClick={onToggle}
      aria-expanded={false}
      aria-label={t('notebook.sidebar.expand-item', 'Expand {{label}}', {
        label,
        interpolation: { escapeValue: false },
      })}
    >
      <Icon name={iconFor(cell)} className={styles.icon} />
      <span className={cx(styles.label, !summary && styles.placeholder)}>{label}</span>
      <Icon name="angle-right" className={styles.chevron} />
    </button>
  );
}

/** The chevron an open item shows in the narrow sidebar, to fold it again. */
export function NotebookFoldToggle({
  onToggle,
  label,
  className,
}: {
  onToggle: () => void;
  label: string;
  className?: string;
}) {
  const styles = useStyles2(getStyles);

  return (
    <button
      type="button"
      className={cx(styles.toggle, className)}
      onClick={onToggle}
      aria-expanded={true}
      aria-label={t('notebook.sidebar.collapse-item', 'Collapse {{label}}', {
        label,
        interpolation: { escapeValue: false },
      })}
    >
      <Icon name="angle-down" />
    </button>
  );
}

/** Re-reads the panel title when it changes, since the cell's own state does not. */
function useCellSummary(cell: NotebookCellItem): string {
  const { body } = cell.useState();
  return useSyncExternalStore(
    (onChange) => {
      const subscription = body?.subscribeToState(onChange);
      return () => subscription?.unsubscribe();
    },
    () => cellSummary(cell)
  );
}

function iconFor(cell: NotebookCellItem): IconName {
  const { body, content } = cell.state;
  if (body) {
    return 'graph-bar';
  }
  if (content?.kind === 'Code') {
    return 'brackets-curly';
  }
  return isHeadingCell(cell) ? 'text-fields' : 'align-left';
}

function emptyLabel(cell: NotebookCellItem): string {
  if (cell.state.body) {
    return t('notebook.sidebar.untitled-panel', 'Untitled panel');
  }
  return cell.state.content?.kind === 'Code'
    ? t('notebook.sidebar.empty-code', 'Empty code block')
    : t('notebook.sidebar.empty-text', 'Empty note');
}

const getStyles = (theme: GrafanaTheme2) => ({
  row: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(1),
    width: '100%',
    minHeight: theme.spacing(4),
    // Less on the right, so the chevron's centre lines up with an open item's 24px fold toggle.
    padding: theme.spacing(0.5, 0.5, 0.5, 1),
    background: 'none',
    border: 'none',
    borderRadius: theme.shape.radius.default,
    color: theme.colors.text.primary,
    fontSize: theme.typography.body.fontSize,
    textAlign: 'left',
    cursor: 'pointer',
    '&:hover': {
      background: theme.colors.action.hover,
    },
    '&:focus-visible': getFocusStyles(theme),
  }),
  heading: css({
    fontWeight: theme.typography.fontWeightMedium,
  }),
  icon: css({
    flexShrink: 0,
    color: theme.colors.text.secondary,
  }),
  label: css({
    flex: 1,
    minWidth: 0,
    overflow: 'hidden',
    textOverflow: 'ellipsis',
    whiteSpace: 'nowrap',
  }),
  placeholder: css({
    color: theme.colors.text.secondary,
  }),
  chevron: css({
    flexShrink: 0,
    color: theme.colors.text.secondary,
  }),
  toggle: css({
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'center',
    width: theme.spacing(3),
    height: theme.spacing(3),
    padding: 0,
    background: 'none',
    border: 'none',
    borderRadius: theme.shape.radius.default,
    color: theme.colors.text.secondary,
    cursor: 'pointer',
    '&:hover': {
      color: theme.colors.text.primary,
      background: theme.colors.action.hover,
    },
    '&:focus-visible': getFocusStyles(theme),
  }),
});
