import { css, cx } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, useStyles2 } from '@grafana/ui';

import { useCommentsAnchor } from '../../../../comments/CommentsExtension';

import { NOTEBOOK_CELL_CONTROLS_CLASS, NOTEBOOK_CELL_CONTROLS_PINNED_CLASS } from './cellClassNames';

interface Props {
  /** What the comments anchor to: the cell's element name. */
  anchorId: string;
}

/**
 * The notebook's entry point to a cell's comments, in a strip beside the cell that the comment boxes float
 * beside. A cell with comments shows its box all the time, so the strip is empty. A cell without any shows
 * a button for a first one, revealed with the cell's other controls. The comments UI only supplies what
 * this needs (see useCommentsAnchor); what it looks like and when it shows are the notebook's decisions.
 * Renders nothing where comments are not available.
 */
export function NotebookCommentButton({ anchorId }: Props) {
  const styles = useStyles2(getStyles);
  const anchor = useCommentsAnchor(anchorId);

  if (!anchor) {
    return null;
  }

  const { count, isActive, toggle, setElement, canWrite } = anchor;
  // Someone who cannot comment has nothing to add to a cell without comments.
  const showButton = canWrite && count === 0;
  const label = isActive ? t('notebook.comments.hide', 'Hide comments') : t('notebook.comments.add', 'Add comment');

  return (
    <div
      ref={setElement}
      className={cx(
        styles.gutter,
        showButton && [
          styles.hidden,
          NOTEBOOK_CELL_CONTROLS_CLASS,
          isActive && [styles.revealed, NOTEBOOK_CELL_CONTROLS_PINNED_CLASS],
        ]
      )}
    >
      {showButton && (
        <Button
          className={styles.toggle}
          variant="secondary"
          fill={isActive ? 'solid' : 'text'}
          size="sm"
          icon="comment-alt"
          aria-expanded={isActive}
          aria-label={label}
          tooltip={label}
          onClick={toggle}
        />
      )}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  // A strip as tall as the cell, in the right gutter the document column leaves free, with the button
  // inset from its top. The strip is part of the cell's hover area, so the pointer can reach the button
  // from anywhere along the cell rather than only along the button's own row. The button's top is the
  // block actions' (spacing(2)) less half the difference between this 24px button and their 16px icon, so
  // the two centres line up.
  gutter: css({
    position: 'absolute',
    top: 0,
    bottom: 0,
    left: '100%',
    display: 'flex',
    alignItems: 'flex-start',
    paddingTop: `calc(${theme.spacing(2)} - ${theme.spacing(0.5)})`,
    paddingLeft: theme.spacing(2),
    pointerEvents: 'none',
  }),
  // Hidden until the cell's hover rule reveals it, like the block actions.
  hidden: css({
    opacity: 0,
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
