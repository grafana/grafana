import { css, cx } from '@emotion/css';
import { Draggable } from '@hello-pangea/dnd';
import { type KeyboardEvent, useEffect, useRef, useSyncExternalStore } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { type VizPanel } from '@grafana/scenes';
import { Icon, useStyles2 } from '@grafana/ui';
import { getFocusStyles } from '@grafana/ui/internal';

import { cellSummary, isEmptyMarkdownCell, useNotebookSidebar } from '../../NotebookSidebarContext';
import { type NotebookCellItem } from '../NotebookCellItem';
import { NotebookCellRenderer } from '../NotebookCellRenderer';
import { NotebookFoldToggle } from '../NotebookFoldedRow';
import { resolveScrollAlign } from '../cells/focusExtension';

import { type NotebookBlockType } from './NotebookBlockTypeMenu';
import { NotebookCellActions } from './NotebookCellActions';
import { NotebookCellAddButton } from './NotebookCellAddButton';
import { NOTEBOOK_CELL_CONTROLS_CLASS, NOTEBOOK_CELL_FRAME_CLASS, NOTEBOOK_CELL_KEY_ATTRIBUTE } from './cellClassNames';

/** Hand-written for the same reason as the class above. */
export const NOTEBOOK_CELL_CONTENT_CLASS = 'notebook-cell-content';

/** Which edge of a cell the drop line is drawn on while a drag is in flight. */
export type NotebookCellDropIndicator = 'top' | 'bottom';

export interface NotebookDragState {
  source: number;
  /** null while the pointer is outside the droppable. */
  destination: number | null;
}

interface Props {
  cell: NotebookCellItem;
  /**
   * The cell's position in `cells`. This doubles as the Draggable index, so it must stay dense and
   * 0-based — dnd derives every drop boundary from it. Doubles as the add button's insertion index,
   * since that button inserts directly above this cell.
   */
  index: number;
  isEditing?: boolean;
  /**
   * Set on the cell the reader just inserted. The layout owns it rather than the cell: only one cell
   * takes the caret, and which one is a fact about the list, not about any cell in it.
   */
  autoFocus?: boolean;
  /**
   * A nonce, defined exactly when `autoFocus` is true and bumped on every fresh focus request for this
   * cell (see NotebookLayoutManagerRenderer's `focusRequest` state) — passed through to MarkdownCell's
   * useFocusExtension, which explains why a nonce and not a boolean is needed here.
   */
  focusRequestId?: number;
  /**
   * Where the caret should land on that focus grant, instead of the document's own end — see
   * MarkdownCell's own `caretOffset` doc comment. Only meaningful together with `focusRequestId`.
   */
  caretOffset?: number;
  scrollAlign?: ScrollLogicalPosition;
  /** True while any cell in the notebook is being dragged, not only this one. */
  isDragActive?: boolean;
  dropIndicator?: NotebookCellDropIndicator;
  /** Forwarded to this cell's add button, which passes this cell's own `index` — an insert above it. */
  onAdd?: (type: NotebookBlockType, index: number) => void;
  /** "New from Saved Queries": forwarded to this cell's add button, offset the same way as `onAdd`. */
  onAddSavedQuery?: (index: number) => void;
  /**
   * Supplied by the layout, which owns the cells list. Optional so the frame stays renderable on its
   * own; the actions bar is left out entirely when they are absent, rather than shown doing nothing.
   */
  onDuplicate?: () => void;
  onDelete?: () => void;
  /**
   * Enter's "split into a new block" gesture — a genuinely new cell is inserted right after this one
   * and takes the caret, wherever in the document this cell happens to be. `remainder` is whatever
   * text sat after the caret (already removed from this cell), for the caller to seed into the new
   * one. A `marker` argument (`'- '`, or the next number) means Enter was pressed on a non-empty list
   * item — the caller seeds it ahead of `remainder` so the list continues there.
   */
  onAdvance?: (remainder: string, marker?: string) => void;
  /**
   * Re-requests the caret for this same cell after something else moved it away without meaning to —
   * currently just the "/" menu any empty markdown cell offers.
   */
  onFocusRequest?: () => void;
  /**
   * ArrowUp/ArrowDown once there's nowhere further to go inside this cell — a Markdown/Code cell
   * decides that itself (see their own boundary-aware keymaps) and calls this the same way a
   * Panel/Collapsed cell does from the frame's own onKeyDown below, since neither has a caret of its
   * own to ask.
   */
  onNavigate?: (direction: 'up' | 'down') => void;
  /**
   * Backspace on an empty editor. The editor decides whether its document is empty (it knows the
   * live caret and text before the next React render); the layout decides which cell gets the caret
   * once the empty one is gone.
   */
  onBackspace?: () => void;
  /** Inside a folded section in the narrow sidebar. Still rendered, so drag indices stay dense. */
  hidden?: boolean;
}

/**
 * One notebook cell plus its edit-mode controls: a drag handle and an add-cell button in the left
 * gutter, both revealed by hovering (or focusing into) the cell. The cell renderer itself stays a pure
 * content dispatcher, so everything about editing lives here.
 */
/**
 * The cell's own state doesn't change when its panel is renamed, so reading `body.state.title` during
 * render would leave the label stale. Not `body.useState()`: markdown and code cells have no body, and
 * a hook can't be called conditionally.
 */
function usePanelTitle(body: VizPanel | undefined): string | undefined {
  return useSyncExternalStore(
    (onChange) => {
      const subscription = body?.subscribeToState((next, previous) => {
        if (next.title !== previous.title) {
          onChange();
        }
      });

      return () => subscription?.unsubscribe();
    },
    () => body?.state.title
  );
}

export function NotebookCellFrame({
  cell,
  index,
  isEditing,
  autoFocus,
  focusRequestId,
  caretOffset,
  scrollAlign,
  isDragActive,
  dropIndicator,
  onAdd,
  onAddSavedQuery,
  onDuplicate,
  onDelete,
  onAdvance,
  onFocusRequest,
  onNavigate,
  onBackspace,
  hidden,
}: Props) {
  const styles = useStyles2(getStyles);
  const { collapsed, body, content } = cell.useState();
  const sidebar = useNotebookSidebar();
  // The narrow sidebar: a thin grip margin on the left, "+" moves right beside the block actions.
  const compact = Boolean(sidebar?.foldable);
  const folded = compact && !sidebar?.isOpen(cell);
  const highlighted = Boolean(cell.state.key) && sidebar?.highlightedKey === cell.state.key;
  // A folded panel is a row, so it takes the same block actions as a note. In the narrow sidebar every
  // item does, so + / ⋮ / fold read the same way down the column.
  const showsFrameActions = !body || collapsed || folded || compact;
  const canFold = Boolean(compact && sidebar && !isEmptyMarkdownCell(cell));
  // Markdown/Code hand a focus grant to their own editor's caret (via useFocusExtension) and detect
  // an ArrowUp/Down boundary themselves. A Panel or Collapsed cell has no caret to do either with, so
  // the frame itself stands in for both below.
  const isEditorCell = !collapsed && !folded && !body && (content?.kind === 'Markdown' || content?.kind === 'Code');

  // Not elementName: it ends in a random suffix, which a screen reader would spell out.
  const panelTitle = usePanelTitle(body);
  const frameLabel = collapsed
    ? panelTitle
      ? t('notebook.cell.frame.aria-label-collapsed-titled', 'Collapsed block: {{title}}', { title: panelTitle })
      : t('notebook.cell.frame.aria-label-collapsed-untitled', 'Collapsed block')
    : panelTitle
      ? t('notebook.cell.frame.aria-label-panel-titled', 'Visualization block: {{title}}', { title: panelTitle })
      : t('notebook.cell.frame.aria-label-panel-untitled', 'Visualization block');
  const dragHandleLabel = t('notebook.cell.drag-handle', 'Drag to reorder');

  const frameRef = useRef<HTMLDivElement>(null);
  const pendingAutoFocus = useRef(Boolean(autoFocus && isEditing && !isEditorCell));
  const previousFocusRequestId = useRef(focusRequestId);

  const focusFrame = () => {
    const node = frameRef.current;
    if (!node) {
      return;
    }
    node.focus({ preventScroll: true });
    node.scrollIntoView({ block: resolveScrollAlign(node, scrollAlign), inline: 'nearest' });
  };

  useEffect(() => {
    if (isEditorCell || !isEditing) {
      return;
    }
    if (pendingAutoFocus.current) {
      pendingAutoFocus.current = false;
      previousFocusRequestId.current = focusRequestId;
      focusFrame();
      return;
    }
    const isFreshRequest = focusRequestId !== undefined && focusRequestId !== previousFocusRequestId.current;
    previousFocusRequestId.current = focusRequestId;
    if (isFreshRequest) {
      focusFrame();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- focusFrame is a fresh closure every render over the same ref/callback shape; only the nonce/mode inputs should re-run this
  }, [focusRequestId, isEditing, isEditorCell]);

  // What just landed from Add to notebook scrolls into view.
  useEffect(() => {
    if (highlighted) {
      frameRef.current?.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
    }
  }, [highlighted]);

  const onFrameKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    // Only when the bare frame itself is focused — never for a key bubbling up from something
    // interactive inside it (a panel's own legend, menu, etc.), which owns its own arrow keys.
    if (event.target !== event.currentTarget) {
      return;
    }

    if (event.ctrlKey || event.altKey || event.shiftKey || event.metaKey) {
      return;
    }
    if (event.key === 'ArrowUp') {
      event.preventDefault();
      onNavigate?.('up');
    } else if (event.key === 'ArrowDown') {
      event.preventDefault();
      onNavigate?.('down');
    }
  };

  return (
    <Draggable draggableId={cell.state.key!} index={index} isDragDisabled={!isEditing}>
      {(dragProvided, dragSnapshot) => (
        <div
          ref={(node) => {
            dragProvided.innerRef(node);
            frameRef.current = node;
          }}
          {...dragProvided.draggableProps}
          {...{ [NOTEBOOK_CELL_KEY_ATTRIBUTE]: cell.state.key }}
          tabIndex={isEditing && !isEditorCell ? 0 : undefined}
          onKeyDown={!isEditorCell ? onFrameKeyDown : undefined}
          role={!isEditorCell ? 'group' : undefined}
          aria-label={!isEditorCell ? frameLabel : undefined}
          className={cx(
            NOTEBOOK_CELL_FRAME_CLASS,
            styles.frame,
            isEditing && styles.frameEditing,
            isEditing && compact && styles.frameCompact,
            !isEditorCell && styles.frameFocusable,
            highlighted && styles.highlighted,
            hidden && styles.hidden,
            dragSnapshot.isDragging && styles.dragging,
            (dragSnapshot.isDragging || isDragActive) && styles.controlsHidden,
            dropIndicator === 'top' && styles.dropLineTop,
            dropIndicator === 'bottom' && styles.dropLineBottom
          )}
        >
          {isEditing && (
            <div
              {...dragProvided.dragHandleProps}
              aria-label={dragHandleLabel}
              className={cx(styles.handle, NOTEBOOK_CELL_CONTROLS_CLASS, folded && styles.handleFolded)}
            >
              {/* Labelled on the handle, not through a Tooltip: Tooltip makes its child a tab stop,
                  so the icon was a second stop with no name. */}
              <Icon title={dragHandleLabel} name="draggabledots" size="md" />
            </div>
          )}

          {isEditing && (
            <NotebookCellAddButton
              index={index}
              onAdd={onAdd}
              onAddSavedQuery={onAddSavedQuery}
              size={compact ? 'sm' : 'md'}
              className={cx(NOTEBOOK_CELL_CONTROLS_CLASS, compact && styles.addCompact, folded && styles.controlFolded)}
            />
          )}

          {isEditing && onDuplicate && onDelete && showsFrameActions && (
            <NotebookCellActions
              onDuplicate={onDuplicate}
              onDelete={onDelete}
              className={cx(
                NOTEBOOK_CELL_CONTROLS_CLASS,
                compact && styles.actionsCompact,
                folded && styles.controlFolded
              )}
            />
          )}

          {/* Rightmost, after + and ⋮, and always shown: folding is how the narrow sidebar is read. */}
          {canFold && (
            <NotebookFoldToggle
              open={!folded}
              onToggle={() => sidebar?.toggle(cell)}
              label={cellSummary(cell) || t('notebook.sidebar.this-item', 'this item')}
              className={cx(styles.foldCompact, folded && styles.controlFolded)}
            />
          )}

          <div
            className={cx(
              NOTEBOOK_CELL_CONTENT_CLASS,
              isEditing && onDuplicate && onDelete && showsFrameActions && styles.contentWithActions,
              isEditing && compact && styles.contentCompact
            )}
          >
            <NotebookCellRenderer
              cell={cell}
              isEditing={Boolean(isEditing)}
              autoFocus={autoFocus}
              focusRequestId={focusRequestId}
              caretOffset={caretOffset}
              scrollAlign={scrollAlign}
              onAdvance={onAdvance}
              onFocusRequest={onFocusRequest}
              onNavigate={onNavigate}
              onBackspace={onBackspace}
              onDuplicate={onDuplicate}
              onDelete={onDelete}
            />
          </div>
        </div>
      )}
    </Draggable>
  );
}

/**
 * Which edge of cell `index` the drop line goes on, for the drag currently in flight.
 
 */
export function getCellDropIndicator(
  drag: NotebookDragState | null,
  index: number
): NotebookCellDropIndicator | undefined {
  if (!drag || drag.destination === null || drag.destination === drag.source || drag.destination !== index) {
    return undefined;
  }

  return drag.destination > drag.source ? 'bottom' : 'top';
}

const getStyles = (theme: GrafanaTheme2) => ({
  frame: css({
    position: 'relative',
    scrollMarginTop: theme.spacing(14),
    scrollMarginBottom: theme.spacing(4),
  }),
  frameEditing: css({
    // Wide enough for the drag handle and the add-cell button side by side.
    paddingLeft: theme.spacing(7),
    marginLeft: theme.spacing(-7),
    paddingTop: theme.spacing(1),
    [theme.breakpoints.up('md')]: {
      paddingLeft: theme.spacing(10),
      marginLeft: theme.spacing(-10),
    },
    [`&:hover > .${NOTEBOOK_CELL_CONTROLS_CLASS}, &:focus-within > .${NOTEBOOK_CELL_CONTROLS_CLASS}`]: {
      opacity: 1,
      pointerEvents: 'auto',
    },
  }),
  frameFocusable: css({
    '&:focus': {
      outline: 'none',
    },
    [`&:focus > .${NOTEBOOK_CELL_CONTENT_CLASS}`]: {
      outline: `1px dashed ${theme.colors.accent.main}`,
      outlineOffset: 0,
      borderRadius: theme.shape.radius.default,
    },
  }),
  handle: css({
    position: 'absolute',
    left: 0,
    width: theme.spacing(3),
    height: theme.spacing(3),
    top: theme.spacing(2),
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'center',
    borderRadius: theme.shape.radius.default,
    color: theme.colors.text.secondary,
    cursor: 'grab',
    opacity: 0,
    '@media (hover: none)': { opacity: 1 },
    '&:hover': {
      color: theme.colors.text.primary,
      backgroundColor: theme.colors.action.hover,
    },
    '&:active': {
      cursor: 'grabbing',
    },
    // dragHandleProps makes this a tab stop, and a tab stop at opacity 0 is a focus trap for sighted
    // keyboard users. The frame's :focus-within reveals it; this makes the ring visible.
    '&:focus-visible': getFocusStyles(theme),
    [theme.transitions.handleMotion('no-preference', 'reduce')]: {
      transition: theme.transitions.create('opacity'),
    },
  }),
  contentWithActions: css({
    paddingRight: theme.spacing(4),
  }),
  frameCompact: css({
    paddingLeft: theme.spacing(3),
    marginLeft: 0,
    [theme.breakpoints.up('md')]: {
      paddingLeft: theme.spacing(3),
      marginLeft: 0,
    },
  }),
  // Room for "+" and the block actions on the right.
  // Room on the right for + / ⋮ / fold, 20px each.
  contentCompact: css({
    paddingRight: theme.spacing(8.5),
  }),
  // The narrow sidebar's controls, right to left: fold, ⋮, +. 20px boxes centred on the handle's line.
  addCompact: css({
    left: 'auto',
    right: theme.spacing(5.5),
    top: theme.spacing(2.25),
    width: theme.spacing(2.5),
    height: theme.spacing(2.5),
  }),
  actionsCompact: css({
    right: theme.spacing(3),
    top: theme.spacing(2.25),
    width: theme.spacing(2.5),
    height: theme.spacing(2.5),
    justifyContent: 'center',
  }),
  foldCompact: css({
    position: 'absolute',
    right: theme.spacing(0.5),
    top: theme.spacing(2.25),
    zIndex: 2,
  }),
  // A folded row is 32px tall, so its controls move up to the row's centre line.
  handleFolded: css({
    top: theme.spacing(1.5),
  }),
  controlFolded: css({
    top: theme.spacing(1.75),
  }),
  highlighted: css({
    [`& > .${NOTEBOOK_CELL_CONTENT_CLASS}`]: {
      borderRadius: theme.shape.radius.default,
      background: theme.colors.primary.transparent,
      [theme.transitions.handleMotion('no-preference', 'reduce')]: {
        transition: theme.transitions.create('background-color', { duration: 600 }),
      },
    },
  }),
  hidden: css({
    display: 'none',
  }),
  dragging: css({
    opacity: 0.9,
    '&::before': {
      content: '""',
      position: 'absolute',
      zIndex: -1,
      pointerEvents: 'none',
      top: 0,
      right: 0,
      bottom: 0,
      left: theme.spacing(7),
      [theme.breakpoints.up('md')]: {
        left: theme.spacing(10),
      },
      backgroundColor: theme.colors.background.primary,
      borderRadius: theme.shape.radius.default,
      boxShadow: theme.flags.visualDesignRefresh ? theme.shadows.z2 : theme.shadows.z3,
    },
  }),
  controlsHidden: css({
    [`& .${NOTEBOOK_CELL_CONTROLS_CLASS}`]: {
      visibility: 'hidden',
    },
  }),
  dropLineTop: css({
    '&::before': dropLine(theme, 'top'),
  }),
  dropLineBottom: css({
    '&::after': dropLine(theme, 'bottom'),
  }),
});

// A bar on the frame's edge marking where the cell would land. Absolute, so it adds no height mid-drag.
function dropLine(theme: GrafanaTheme2, edge: NotebookCellDropIndicator) {
  return {
    content: '""',
    position: 'absolute' as const,
    [edge]: 0,
    // Matches frameEditing's gutter padding-left, so the line still starts at the cell's own content
    // edge rather than bleeding into the wider hit-box reserved for the drag handle and add button.
    left: theme.spacing(7),
    [theme.breakpoints.up('md')]: {
      left: theme.spacing(10),
    },
    right: 0,
    height: 2,
    borderRadius: theme.shape.radius.default,
    backgroundColor: theme.colors.primary.border,
    pointerEvents: 'none' as const,
  };
}
