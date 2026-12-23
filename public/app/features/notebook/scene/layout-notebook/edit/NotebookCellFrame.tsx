import { css, cx } from '@emotion/css';
import { Draggable } from '@hello-pangea/dnd';
import { type KeyboardEvent, useEffect, useRef, useState, useSyncExternalStore } from 'react';

import { colorManipulator, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { type VizPanel } from '@grafana/scenes';
import { Icon, useStyles2 } from '@grafana/ui';
import { getFocusStyles } from '@grafana/ui/internal';

import { useCommentsAnchor } from '../../../../comments/CommentsExtension';
import { type NotebookCellItem } from '../NotebookCellItem';
import { NotebookCellRenderer } from '../NotebookCellRenderer';
import { resolveScrollAlign } from '../cells/focusExtension';

import { type NotebookBlockType } from './NotebookBlockTypeMenu';
import { NotebookCellActions } from './NotebookCellActions';
import { NotebookCellAddButton } from './NotebookCellAddButton';
import { NotebookCellComments } from './NotebookCellComments';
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
}: Props) {
  const styles = useStyles2(getStyles);
  // Every cell with comments shows its box, so the cell says which comments are its own: lightly while it
  // has some, strongly while its box is the one the user is on. Going into the cell, by click or focus,
  // makes its box the active one; going into one without comments lets go of whichever was.
  const comments = useCommentsAnchor(cell.state.elementName);
  const commentCount = comments?.count ?? 0;
  const hasComments = commentCount > 0;
  const activateComments = comments?.activate;
  const releaseComments = comments?.release;
  const setCommentsContent = comments?.setContent;
  const contentRef = useRef<HTMLDivElement>(null);

  // Native listeners rather than handlers on the div: the content is not itself interactive, and what it
  // listens for is only a mouse or focus arriving somewhere inside it, which the keyboard does by focus.
  // A panel or collapsed cell has the frame itself take that focus (see focusFrame), which `focusin` on the
  // content never hears: `focus` on the frame does, and unlike `focusin` it is not heard for the controls
  // inside it, such as the comment button, which does its own activating.
  useEffect(() => {
    const node = contentRef.current;
    const frame = frameRef.current;
    if (!node || !frame || !activateComments || !releaseComments) {
      return;
    }
    const goIntoCell = hasComments ? activateComments : releaseComments;
    node.addEventListener('click', goIntoCell);
    node.addEventListener('focusin', goIntoCell);
    frame.addEventListener('focus', goIntoCell);
    return () => {
      node.removeEventListener('click', goIntoCell);
      node.removeEventListener('focusin', goIntoCell);
      frame.removeEventListener('focus', goIntoCell);
    };
  }, [hasComments, activateComments, releaseComments]);

  // The cell's own content is the cell as far as comments go: the gutters around it, where the drag handle and
  // the comment button sit, are not, so a click there is a click away from it.
  useEffect(() => {
    setCommentsContent?.(contentRef.current);
    return () => setCommentsContent?.(null);
  }, [setCommentsContent]);

  const { collapsed, body, content } = cell.useState();
  // Markdown/Code hand a focus grant to their own editor's caret (via useFocusExtension) and detect
  // an ArrowUp/Down boundary themselves. A Panel or Collapsed cell has no caret to do either with, so
  // the frame itself stands in for both below.
  const isEditorCell = !collapsed && !body && (content?.kind === 'Markdown' || content?.kind === 'Code');
  const isMarkdownCell = !collapsed && !body && content?.kind === 'Markdown';

  // Per cell and not saved: someone checking one block's Markdown doesn't want every block, or the
  // next visit, to open as source. Leaving edit mode puts the cell back to the preview.
  const [sourceMode, setSourceMode] = useState(false);
  const [wasEditing, setWasEditing] = useState(isEditing);
  if (isEditing !== wasEditing) {
    setWasEditing(isEditing);
    if (!isEditing) {
      setSourceMode(false);
    }
  }
  const toggleSource = () => {
    const next = !sourceMode;
    setSourceMode(next);
    cell.getParentLayout().reportMarkdownSourceToggled(next);
  };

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
            commentCount > 0 && styles.frameCommented,
            !isEditorCell && styles.frameFocusable,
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
              className={cx(styles.handle, NOTEBOOK_CELL_CONTROLS_CLASS)}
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
              className={NOTEBOOK_CELL_CONTROLS_CLASS}
            />
          )}

          {isEditing && onDuplicate && onDelete && (!body || collapsed) && (
            <NotebookCellActions
              onDuplicate={onDuplicate}
              onDelete={onDelete}
              sourceMode={sourceMode}
              onToggleSource={isMarkdownCell ? toggleSource : undefined}
              className={NOTEBOOK_CELL_CONTROLS_CLASS}
            />
          )}

          <NotebookCellComments cell={cell} />

          <div
            ref={contentRef}
            className={cx(
              NOTEBOOK_CELL_CONTENT_CLASS,
              isEditing && onDuplicate && onDelete && (!body || collapsed) && styles.contentWithActions,
              isEditing && onDuplicate && onDelete && isMarkdownCell && styles.contentWithSourceToggle,
              commentCount > 0 && (comments?.isActive ? styles.commentsActive : styles.commentsPresent)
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
              sourceMode={isMarkdownCell && sourceMode}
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
    // On the frame, not only while editing: the comment button is a control a reader gets too.
    [`&:hover > .${NOTEBOOK_CELL_CONTROLS_CLASS}, &:focus-within > .${NOTEBOOK_CELL_CONTROLS_CLASS}`]: {
      opacity: 1,
      pointerEvents: 'auto',
    },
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
  }),
  // The outline that marks a cell with comments stands off the cell, so two such cells in a row would run
  // into each other without room for both.
  frameCommented: css({
    paddingBottom: theme.spacing(1.5),
    // The focus outline of a panel or collapsed cell gives way to the comments' (see commentsPresent), so the
    // ring is drawn as a shadow, inside it.
    [`&:focus > .${NOTEBOOK_CELL_CONTENT_CLASS}`]: {
      boxShadow: `0 0 0 1px ${theme.colors.accent.main}`,
    },
    // Forced colors strips shadows and paints every outline in one colour, so focus is told apart by dashing
    // the comments' outline, which needs the same specificity as theirs to win.
    [`&&&&:focus > .${NOTEBOOK_CELL_CONTENT_CLASS}`]: {
      '@media (forced-colors: active)': {
        outlineStyle: 'dashed',
      },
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
  // A text block's actions bar also holds the source toggle, so the text keeps clear of two buttons.
  contentWithSourceToggle: css({
    paddingRight: theme.spacing(7),
  }),
  // `&&&&`: a focused panel or collapsed cell paints its own dashed outline on this node (see frameFocusable),
  // which would otherwise replace these, the active one included.
  commentsPresent: css({
    '&&&&': {
      outline: `2px solid ${colorManipulator.alpha(theme.colors.accent.border, 0.35)}`,
      outlineOffset: theme.spacing(0.5),
      borderRadius: theme.shape.radius.default,
    },
  }),
  commentsActive: css({
    '&&&&': {
      outline: `2px solid ${theme.colors.accent.border}`,
      outlineOffset: theme.spacing(0.5),
      borderRadius: theme.shape.radius.default,
    },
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
