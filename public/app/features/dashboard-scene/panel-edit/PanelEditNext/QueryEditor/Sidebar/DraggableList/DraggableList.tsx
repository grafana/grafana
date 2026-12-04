import { css } from '@emotion/css';
import { type DragStart, type DragUpdate, type DropResult, type ResponderProvided } from '@hello-pangea/dnd';
import { type ReactNode, useEffect, useRef } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { useStyles2, useTheme2 } from '@grafana/ui';
import { useDragAndDrop } from '@grafana/ui/internal';

import { SIDEBAR_CARD_HEIGHT, SIDEBAR_CARD_INDENT, SIDEBAR_CARD_SPACING } from '../../../constants';

import { DRAG_HANDLE_ATTR, DragHandleContext } from './DragHandle';
import { useDropIndicator } from './useDropIndicator';

const DRAGGABLE_ITEM_ATTR = 'data-draggable-list-item';
// Mirrors the elements @hello-pangea/dnd already refuses to start a drag from.
const NATIVE_INTERACTIVE_SELECTOR =
  'input, button, textarea, select, option, optgroup, video, audio, [contenteditable=""], [contenteditable="true"]';

/**
 * The whole item stays the drag handle so mouse drags can start anywhere on it, which means the
 * library's keyboard sensor would also lift the item on Space from any focusable control inside it
 * (such as a card's select control). Keyboard drags must only start from <DragHandle />.
 *
 * The keyboard sensor listens on window in the capture phase and ignores events that are already
 * defaultPrevented. Registering at module load puts this listener ahead of it: the sensor binds
 * when a DragDropContext mounts and re-binds after every drag, so it is always registered later.
 */
function guardKeyboardDrag(event: KeyboardEvent) {
  const target = event.target;
  if (!(target instanceof Element)) {
    return;
  }

  if (event.key === 'Escape') {
    // The library cancels the drag but lets Escape propagate, so the dashboard keybinding would
    // also exit panel edit. Stopping propagation on window still runs the library's listener.
    if (document.querySelector(`[${DRAGGABLE_ITEM_ATTR}][data-is-dragging]`)) {
      event.stopPropagation();
    }
    return;
  }

  if (
    event.key === ' ' &&
    target.closest(`[${DRAGGABLE_ITEM_ATTR}]`) &&
    !target.closest(`[${DRAG_HANDLE_ATTR}]`) &&
    !target.closest(NATIVE_INTERACTIVE_SELECTOR)
  ) {
    event.preventDefault();
  }
}

if (typeof window !== 'undefined') {
  window.addEventListener('keydown', guardKeyboardDrag, { capture: true });
}

interface DraggableListProps<T> {
  droppableId: string;
  items: T[];
  keyExtractor: (item: T) => string;
  /** Names the item in the drag handle label and in screen reader announcements. */
  getItemLabel: (item: T) => string;
  renderItem: (item: T) => ReactNode;
  onDragStart?: () => void;
  onDragEnd: (result: DropResult) => void;
  isDragDisabled?: boolean;
}

export function DraggableList<T>({
  droppableId,
  items,
  keyExtractor,
  getItemLabel,
  renderItem,
  onDragStart,
  onDragEnd,
  isDragDisabled = false,
}: DraggableListProps<T>) {
  const { DragDropContext, Draggable, Droppable } = useDragAndDrop();
  const styles = useStyles2(getStyles);
  const theme = useTheme2();
  const focusIndexAfterDropRef = useRef<number | null>(null);

  const { indicator, containerRef, handleBeforeCapture, handleDragStart, handleDragUpdate, handleDragEnd } =
    useDropIndicator({
      itemHeight: SIDEBAR_CARD_HEIGHT,
      itemSpacing: theme.spacing.gridSize * SIDEBAR_CARD_SPACING,
      onDragStart,
      onDragEnd,
    });

  // Item keys can be index-based (transformations), so a reorder remounts the moved item and
  // drops keyboard focus. Put it back on the moved item's handle once the reordered items render.
  useEffect(() => {
    const index = focusIndexAfterDropRef.current;
    if (index === null) {
      return;
    }
    focusIndexAfterDropRef.current = null;
    const item = containerRef.current?.querySelectorAll(`[${DRAGGABLE_ITEM_ATTR}]`)[index];
    const handle = item?.querySelector(`[${DRAG_HANDLE_ATTR}]`);
    if (handle instanceof HTMLElement) {
      handle.focus();
    }
  }, [items, containerRef]);

  const getLabel = (draggableId: string) => {
    const item = items.find((candidate) => keyExtractor(candidate) === draggableId);
    return item ? getItemLabel(item) : draggableId;
  };

  const onListDragStart = (start: DragStart, provided: ResponderProvided) => {
    focusIndexAfterDropRef.current = null;
    handleDragStart(start);
    provided.announce(
      t('query-editor-next.sidebar.drag-announce-start', 'Picked up {{item}} at position {{position}} of {{total}}.', {
        item: getLabel(start.draggableId),
        position: start.source.index + 1,
        total: items.length,
      })
    );
  };

  const onListDragUpdate = (update: DragUpdate, provided: ResponderProvided) => {
    handleDragUpdate(update);
    const item = getLabel(update.draggableId);
    provided.announce(
      update.destination
        ? t('query-editor-next.sidebar.drag-announce-move', 'Moved {{item}} to position {{position}} of {{total}}.', {
            item,
            position: update.destination.index + 1,
            total: items.length,
          })
        : t('query-editor-next.sidebar.drag-announce-outside', '{{item}} is outside the list.', { item })
    );
  };

  const onListDragEnd = (result: DropResult, provided: ResponderProvided) => {
    const item = getLabel(result.draggableId);
    const total = items.length;
    if (result.reason === 'DROP' && result.destination) {
      if (result.mode === 'SNAP' && result.destination.index !== result.source.index) {
        focusIndexAfterDropRef.current = result.destination.index;
      }
      provided.announce(
        t('query-editor-next.sidebar.drag-announce-drop', 'Dropped {{item}} at position {{position}} of {{total}}.', {
          item,
          position: result.destination.index + 1,
          total,
        })
      );
    } else {
      provided.announce(
        t(
          'query-editor-next.sidebar.drag-announce-cancel',
          'Reordering cancelled. {{item}} returned to position {{position}} of {{total}}.',
          { item, position: result.source.index + 1, total }
        )
      );
    }
    handleDragEnd(result);
  };

  return (
    <DragDropContext
      dragHandleUsageInstructions={t(
        'query-editor-next.sidebar.drag-handle-instructions',
        'Press Space to pick up. While dragging, use the arrow keys to move, Space to drop, or Escape to cancel.'
      )}
      onBeforeCapture={handleBeforeCapture}
      onDragStart={onListDragStart}
      onDragUpdate={onListDragUpdate}
      onDragEnd={onListDragEnd}
    >
      <Droppable droppableId={droppableId} direction="vertical">
        {(dropProvided) => (
          <div
            ref={(el) => {
              dropProvided.innerRef(el);
              containerRef.current = el;
            }}
            {...dropProvided.droppableProps}
            className={styles.droppable}
          >
            {items.map((item, index) => {
              const key = keyExtractor(item);
              return (
                <Draggable key={key} draggableId={key} index={index} isDragDisabled={isDragDisabled}>
                  {(dragProvided, dragSnapshot) => {
                    const describedBy = dragProvided.dragHandleProps?.['aria-describedby'];
                    return (
                      <div
                        ref={dragProvided.innerRef}
                        {...dragProvided.draggableProps}
                        {...dragProvided.dragHandleProps}
                        // The rendered card is the interactive control; a button role here would nest it inside another button.
                        // Keyboard users reorder through <DragHandle />, which carries the usage instructions instead.
                        role={undefined}
                        aria-describedby={undefined}
                        tabIndex={-1}
                        className={styles.draggableItem}
                        data-is-dragging={dragSnapshot.isDragging || undefined}
                        {...{ [DRAGGABLE_ITEM_ATTR]: '' }}
                      >
                        <DragHandleContext.Provider
                          value={describedBy ? { describedBy, itemLabel: getItemLabel(item) } : null}
                        >
                          {renderItem(item)}
                        </DragHandleContext.Provider>
                      </div>
                    );
                  }}
                </Draggable>
              );
            })}
            {indicator && (
              <div className={styles.dropIndicator} style={{ top: indicator.top, height: indicator.height }} />
            )}
            {dropProvided.placeholder}
          </div>
        )}
      </Droppable>
    </DragDropContext>
  );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    droppable: css({
      display: 'flex',
      flexDirection: 'column',
      position: 'relative',
    }),
    draggableItem: css({
      marginBottom: theme.spacing(SIDEBAR_CARD_SPACING),
      '&:last-child': {
        marginBottom: 0,
      },
      '[data-dragging] &': {
        pointerEvents: 'none',
      },
    }),
    dropIndicator: css({
      position: 'absolute',
      left: theme.spacing(SIDEBAR_CARD_INDENT),
      right: theme.spacing(SIDEBAR_CARD_INDENT),
      background: theme.colors.primary.transparent,
      pointerEvents: 'none',
      borderRadius: theme.shape.radius.default,
      overflow: 'hidden',
      '&::before': {
        content: '""',
        position: 'absolute',
        left: 0,
        top: 0,
        bottom: 0,
        width: 3,
        background: theme.colors.primary.border,
      },
    }),
  };
}
