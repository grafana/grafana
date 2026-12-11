import { type DropResult } from '@hello-pangea/dnd';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useState } from 'react';

import { DragHandle } from './DragHandle';
import { DraggableList } from './DraggableList';

interface TestItem {
  id: string;
  label: string;
}

const items: TestItem[] = [
  { id: 'a', label: 'Item A' },
  { id: 'b', label: 'Item B' },
];

const SPACE = { key: ' ', keyCode: 32 };
const ARROW_UP = { key: 'ArrowUp', keyCode: 38 };
const ESCAPE = { key: 'Escape', keyCode: 27 };

function renderList(isDragDisabled?: boolean) {
  return render(
    <DraggableList<TestItem>
      droppableId="test-droppable"
      items={items}
      keyExtractor={(item) => item.id}
      getItemLabel={(item) => item.label}
      renderItem={(item) => <span>{item.label}</span>}
      onDragEnd={(_result: DropResult) => {}}
      isDragDisabled={isDragDisabled}
    />
  );
}

// Mirrors a sidebar card: a focusable select control plus the keyboard drag handle.
function renderCard(item: TestItem, onSelectKeyDown?: (key: string) => void) {
  return (
    <>
      <div role="button" tabIndex={0} aria-label={`Select ${item.label}`} onKeyDown={(e) => onSelectKeyDown?.(e.key)}>
        {item.label}
      </div>
      <DragHandle />
    </>
  );
}

function renderListWithHandles({
  onDragStart = jest.fn(),
  onDragEnd = jest.fn(),
  onSelectKeyDown,
}: {
  onDragStart?: () => void;
  onDragEnd?: (result: DropResult) => void;
  onSelectKeyDown?: (key: string) => void;
} = {}) {
  render(
    <DraggableList<TestItem>
      droppableId="test-droppable"
      items={items}
      keyExtractor={(item) => item.id}
      getItemLabel={(item) => item.label}
      renderItem={(item) => renderCard(item, onSelectKeyDown)}
      onDragStart={onDragStart}
      onDragEnd={onDragEnd}
    />
  );
  return { onDragStart, onDragEnd };
}

// Index-based keys, like transformations: a reorder gives the moved item a new key and remounts it.
function ReorderableList() {
  const [labels, setLabels] = useState(['Item A', 'Item B']);
  const indexedItems = labels.map((label, index) => ({ id: `${label}-${index}`, label }));

  return (
    <DraggableList<TestItem>
      droppableId="test-droppable"
      items={indexedItems}
      keyExtractor={(item) => item.id}
      getItemLabel={(item) => item.label}
      renderItem={(item) => renderCard(item)}
      onDragEnd={(result) => {
        if (!result.destination) {
          return;
        }
        const next = [...labels];
        const [moved] = next.splice(result.source.index, 1);
        next.splice(result.destination.index, 0, moved);
        setLabels(next);
      }}
    />
  );
}

// @hello-pangea/dnd only renders the drag handle attributes when dragging is enabled,
// so their presence/absence is what we assert against.
function getDragHandle(label: string): HTMLElement | null {
  return screen.getByText(label).closest('[data-rfd-drag-handle-draggable-id]');
}

function getDraggableItem(label: string) {
  return screen.getByRole('button', { name: `Select ${label}` }).closest('[data-draggable-list-item]');
}

describe('DraggableList', () => {
  it('renders every item via renderItem', async () => {
    const { container } = renderList();

    await waitFor(() => {
      expect(container.querySelectorAll('[data-rfd-drag-handle-draggable-id]')).toHaveLength(2);
    });

    expect(screen.getByText('Item A')).toBeInTheDocument();
    expect(screen.getByText('Item B')).toBeInTheDocument();
  });

  it('enables dragging by default when isDragDisabled is omitted', async () => {
    renderList();

    await waitFor(() => expect(getDragHandle('Item A')).toBeInTheDocument());
  });

  it('enables dragging when isDragDisabled is false', async () => {
    renderList(false);

    await waitFor(() => expect(getDragHandle('Item A')).toBeInTheDocument());
  });

  it('does not expose the drag handle as a button wrapping the rendered item', async () => {
    render(
      <DraggableList<TestItem>
        droppableId="test-droppable"
        items={items}
        keyExtractor={(item) => item.id}
        getItemLabel={(item) => item.label}
        renderItem={(item) => <button type="button">{item.label}</button>}
        onDragEnd={() => {}}
      />
    );

    await waitFor(() => expect(getDragHandle('Item A')).toBeInTheDocument());

    expect(getDragHandle('Item A')).not.toHaveAttribute('role');
    expect(getDragHandle('Item A')).not.toHaveAttribute('aria-describedby');
    expect(screen.getAllByRole('button').map((button) => button.textContent)).toEqual(['Item A', 'Item B']);
  });

  it('disables dragging when isDragDisabled is true', async () => {
    const { container } = renderList(true);

    await waitFor(() =>
      expect(container.querySelector('[data-rfd-droppable-id="test-droppable"]')).toBeInTheDocument()
    );
    expect(getDragHandle('Item A')).not.toBeInTheDocument();
  });

  describe('keyboard reordering', () => {
    it('labels each item drag handle and describes how to reorder with the keyboard', async () => {
      renderListWithHandles();

      const handle = await screen.findByRole('button', { name: 'Reorder Item B' });

      await waitFor(() =>
        expect(handle).toHaveAccessibleDescription(
          'Press Space to pick up. While dragging, use the arrow keys to move, Space to drop, or Escape to cancel.'
        )
      );
    });

    it('does not render a drag handle while dragging is disabled', async () => {
      render(
        <DraggableList<TestItem>
          droppableId="test-droppable"
          items={items}
          keyExtractor={(item) => item.id}
          getItemLabel={(item) => item.label}
          renderItem={(item) => renderCard(item)}
          onDragEnd={() => {}}
          isDragDisabled
        />
      );

      expect(await screen.findByRole('button', { name: 'Select Item A' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /^Reorder/ })).not.toBeInTheDocument();
    });

    it('lets Space reach the item control without starting a drag', async () => {
      const onSelectKeyDown = jest.fn();
      renderListWithHandles({ onSelectKeyDown });
      await screen.findByRole('button', { name: 'Reorder Item B' });

      const select = screen.getByRole('button', { name: 'Select Item B' });
      select.focus();
      fireEvent.keyDown(select, SPACE);

      expect(onSelectKeyDown).toHaveBeenCalledWith(' ');
      // The library lifts synchronously; only its onDragStart responder is deferred.
      expect(getDraggableItem('Item B')).not.toHaveAttribute('data-is-dragging');
    });

    it('cancels the drag on Escape without letting Escape reach document-level keybindings', async () => {
      const documentEscape = jest.fn();
      const onDocumentKeyDown = (e: KeyboardEvent) => e.key === 'Escape' && documentEscape();
      document.addEventListener('keydown', onDocumentKeyDown);

      try {
        const { onDragStart, onDragEnd } = renderListWithHandles();
        const handle = await screen.findByRole('button', { name: 'Reorder Item B' });

        handle.focus();
        fireEvent.keyDown(handle, SPACE);
        expect(getDraggableItem('Item B')).toHaveAttribute('data-is-dragging');
        await waitFor(() => expect(onDragStart).toHaveBeenCalledTimes(1));

        fireEvent.keyDown(handle, ESCAPE);

        await waitFor(() => expect(onDragEnd).toHaveBeenCalledWith(expect.objectContaining({ reason: 'CANCEL' })));
        expect(documentEscape).not.toHaveBeenCalled();
        expect(handle).toHaveFocus();
      } finally {
        document.removeEventListener('keydown', onDocumentKeyDown);
      }
    });

    it('keeps focus on the moved item when a keyboard reorder remounts it', async () => {
      render(<ReorderableList />);
      const handle = await screen.findByRole('button', { name: 'Reorder Item B' });

      handle.focus();
      fireEvent.keyDown(handle, SPACE);
      fireEvent.keyDown(handle, ARROW_UP);
      fireEvent.keyDown(handle, SPACE);

      await waitFor(() =>
        expect(screen.getAllByRole('button', { name: /^Select/ }).map((button) => button.textContent)).toEqual([
          'Item B',
          'Item A',
        ])
      );
      expect(handle).not.toBeInTheDocument();
      await waitFor(() => expect(screen.getByRole('button', { name: 'Reorder Item B' })).toHaveFocus());
    });
  });
});
