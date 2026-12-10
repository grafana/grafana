import { css, cx } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Button, useStyles2 } from '@grafana/ui';
import { COMPOSER_NATIVE_CONTROL_ATTRIBUTE } from 'app/features/dashboard-scene/composer/composerGeometry';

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

  const { count, isActive, toggle, setElement, canWrite, targetPending } = anchor;
  // Someone who cannot comment has nothing to add to a cell without comments.
  const showButton = canWrite && count === 0;
  const label = isActive ? t('notebook.comments.hide', 'Hide comments') : t('notebook.comments.add', 'Add comment');
  // A notebook that has not been saved has nothing to attach a comment to yet.
  const tooltip = targetPending ? t('notebook.comments.save-first', 'Save the notebook to add comments') : label;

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
          tooltip={tooltip}
          disabled={targetPending}
          onClick={toggle}
          {...{ [COMPOSER_NATIVE_CONTROL_ATTRIBUTE]: '' }}
        />
      )}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  gutter: css({
    position: 'absolute',
    top: 0,
    bottom: 0,
    left: '100%',
    boxSizing: 'border-box',
    width: theme.spacing(5),
    display: 'flex',
    alignItems: 'flex-start',
    paddingTop: `calc(${theme.spacing(2)} - ${theme.spacing(0.5)})`,
    paddingLeft: theme.spacing(2),
    pointerEvents: 'none',
  }),
  // Invisible until the cell's hover rule reveals it, like the block actions, but already there to be
  // hovered: pointing at where the button will appear is what makes it appear.
  hidden: css({
    opacity: 0,
    pointerEvents: 'auto',
    '@media (hover: none)': {
      opacity: 1,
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
