import { css, cx } from '@emotion/css';
import { useEffect } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, useStyles2 } from '@grafana/ui';

import { useCommentsAnchor } from '../../../../comments/CommentsExtension';

import { NOTEBOOK_CELL_CONTROLS_CLASS, NOTEBOOK_CELL_CONTROLS_PINNED_CLASS } from './cellClassNames';

interface Props {
  /** What the comments anchor to: the cell's element name. */
  anchorId: string;
  /** Tells the cell whether its comments are open, so it can show which cell they belong to. */
  onActiveChange?: (active: boolean) => void;
}

/**
 * The notebook's entry point to a cell's comments: a pill with the comment count that opens or closes them,
 * revealed with the cell's other controls. It stays visible while the comments are open or there are any.
 * The comments UI only supplies what the button needs (see useCommentsAnchor); what it looks like, what it
 * says and when it shows are the notebook's decisions. Renders nothing where comments are not available.
 */
export function NotebookCommentButton({ anchorId, onActiveChange }: Props) {
  const styles = useStyles2(getStyles);
  const anchor = useCommentsAnchor(anchorId);
  const isOpen = anchor?.isOpen ?? false;

  useEffect(() => {
    onActiveChange?.(isOpen);
    return () => onActiveChange?.(false);
  }, [isOpen, onActiveChange]);

  // Someone who cannot comment has nothing to open on a cell without comments.
  if (!anchor || (!anchor.canWrite && anchor.count === 0)) {
    return null;
  }

  const { count, toggle, setElement } = anchor;
  const pinned = isOpen || count > 0;
  const label = isOpen
    ? t('notebook.comments.hide', 'Hide comments')
    : count > 0
      ? t('notebook.comments.show', 'Show comments')
      : t('notebook.comments.add', 'Add comment');

  return (
    <div
      className={cx(
        styles.gutter,
        NOTEBOOK_CELL_CONTROLS_CLASS,
        pinned && [styles.revealed, NOTEBOOK_CELL_CONTROLS_PINNED_CLASS]
      )}
    >
      <Button
        ref={setElement}
        className={styles.toggle}
        variant="secondary"
        // No frame while there is nothing to count: an empty outlined pill on every cell is noise.
        fill={isOpen ? 'solid' : count > 0 ? 'outline' : 'text'}
        size="sm"
        icon="comment-alt"
        aria-expanded={isOpen}
        aria-label={count > 0 ? `${label} (${count})` : label}
        tooltip={label}
        onClick={toggle}
      >
        {count > 0 ? count : null}
      </Button>
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  // A strip as tall as the cell, in the right gutter the document column leaves free, with the button
  // inset from its top. The strip is part of the cell's hover area, so the pointer can reach the button
  // from anywhere along the cell rather than only along the button's own row. Hidden until the cell's hover
  // rule reveals it, like the block actions. The button's top is theirs (spacing(2)) less half the
  // difference between this 24px button and their 16px icon, so the two centres line up.
  gutter: css({
    position: 'absolute',
    top: 0,
    bottom: 0,
    left: '100%',
    display: 'flex',
    alignItems: 'flex-start',
    paddingTop: `calc(${theme.spacing(2)} - ${theme.spacing(0.5)})`,
    paddingLeft: theme.spacing(2),
    opacity: 0,
    pointerEvents: 'none',
    '@media (hover: none)': {
      opacity: 1,
      pointerEvents: 'auto',
    },
    [theme.transitions.handleMotion('no-preference', 'reduce')]: {
      transition: theme.transitions.create('opacity'),
    },
  }),
  revealed: css({
    opacity: 1,
    pointerEvents: 'auto',
  }),
  toggle: css({
    borderRadius: theme.shape.radius.pill,
  }),
});
