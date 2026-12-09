import { css, cx } from '@emotion/css';
import { useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Dropdown, IconButton, useStyles2 } from '@grafana/ui';

import { NotebookBlockTypeMenu, type NotebookBlockType } from './NotebookBlockTypeMenu';
import { NOTEBOOK_CELL_CONTROLS_PINNED_CLASS } from './cellClassNames';

interface Props {
  /** This cell's own position, which is also the insertion index: the button always inserts directly above it. */
  index: number;
  onAdd?: (type: NotebookBlockType, index: number) => void;
  /** "New from Saved Queries": opens the saved-queries picker for a block inserted at this index. */
  onAddSavedQuery?: (index: number) => void;
  className?: string;
  size?: 'sm' | 'md';
}

/**
 * The per-cell "add block" button, shown next to the drag handle in edit mode: inserts a new
 * block directly above this cell.
 */
export function NotebookCellAddButton({ index, onAdd, onAddSavedQuery, className, size = 'md' }: Props) {
  const styles = useStyles2(getStyles);
  const [isMenuOpen, setIsMenuOpen] = useState(false);

  return (
    <div
      className={cx(styles.wrapper, className, isMenuOpen && [styles.revealed, NOTEBOOK_CELL_CONTROLS_PINNED_CLASS])}
    >
      <Dropdown
        overlay={
          <NotebookBlockTypeMenu
            onPick={(type) => onAdd?.(type, index)}
            onPickSavedQuery={onAddSavedQuery ? () => onAddSavedQuery(index) : undefined}
          />
        }
        placement="bottom-start"
        onVisibleChange={setIsMenuOpen}
      >
        <IconButton
          name="plus"
          size={size}
          tooltip={t('notebook.add-block.label', 'Click to add above')}
          tooltipPlacement="left"
        />
      </Dropdown>
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  wrapper: css({
    position: 'absolute',
    left: theme.spacing(3.5),
    top: theme.spacing(2),
    width: theme.spacing(3),
    height: theme.spacing(3),
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'center',
    opacity: 0,
    '@media (hover: none)': { opacity: 1 },
    [theme.transitions.handleMotion('no-preference', 'reduce')]: {
      transition: theme.transitions.create('opacity'),
    },
  }),
  revealed: css({
    opacity: 1,
  }),
});
