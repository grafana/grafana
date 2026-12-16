import { DragDropContext, Droppable } from '@hello-pangea/dnd';
import { act, cleanup, fireEvent, render, screen } from 'test/test-utils';

import {
  type CommentsAnchor,
  type CommentsProviderProps,
  CommentsProvider,
  registerComments,
} from '../../../../comments/CommentsExtension';
import { NotebookCellItem } from '../NotebookCellItem';

import { NotebookCellComments } from './NotebookCellComments';
import { NotebookCellFrame } from './NotebookCellFrame';

function Provider({ target, children }: CommentsProviderProps) {
  return (
    <div>
      {`provider for ${target.kind} ${target.name}`}
      {children}
    </div>
  );
}

// What the shared comments UI hands the notebook for a cell; each test says what it wants to see.
let anchor: CommentsAnchor | undefined;
const toggle = jest.fn();
const activate = jest.fn();
const release = jest.fn();
const useAnchor = jest.fn((anchorId: string) => (anchorId === 'md1' ? anchor : undefined));

function buildCell(id?: string) {
  return new NotebookCellItem({
    elementName: 'md1',
    source: 'user',
    id,
    content: { kind: 'Markdown', spec: { text: 'Hello' } },
  });
}

// No editor to load: the frame tests are about what surrounds the cell, not what is in it.
function buildCollapsedCell() {
  return new NotebookCellItem({ elementName: 'md1', source: 'user', collapsed: true });
}

function anAnchor(overrides: Partial<CommentsAnchor> = {}): CommentsAnchor {
  return {
    count: 0,
    isActive: false,
    toggle,
    activate,
    release,
    setElement: jest.fn(),
    setContent: jest.fn(),
    canWrite: true,
    targetPending: false,
    ...overrides,
  };
}

describe('NotebookCellComments', () => {
  beforeEach(() => {
    anchor = anAnchor();
    registerComments({ Provider, useAnchor });
  });

  afterEach(() => {
    cleanup();
    jest.clearAllMocks();
  });

  it('puts an add-comment button on a cell without comments, anchored to its element name', () => {
    render(<NotebookCellComments cell={buildCell('server-id')} />);

    expect(useAnchor).toHaveBeenCalledWith('md1');
    expect(useAnchor).not.toHaveBeenCalledWith('server-id');
    expect(screen.getByRole('button', { name: 'Add comment' })).toHaveAttribute('aria-expanded', 'false');
  });

  it('shows the button disabled, saying why, while the notebook has not been saved', () => {
    anchor = anAnchor({ targetPending: true });

    render(<NotebookCellComments cell={buildCell()} />);

    const button = screen.getByRole('button', { name: 'Add comment' });
    expect(button).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(button);
    expect(toggle).not.toHaveBeenCalled();
  });

  it('shows the button on a cell the server has not given an id yet', () => {
    render(<NotebookCellComments cell={buildCell(undefined)} />);

    expect(screen.getByRole('button', { name: 'Add comment' })).toBeInTheDocument();
  });

  it('opens the box for a first comment on click, and says when it is open', () => {
    const { rerender } = render(<NotebookCellComments cell={buildCell()} />);

    // Not user.click: the strip is `pointer-events: none` until the cell's hover reveals it, which jsdom has no pointer for.
    fireEvent.click(screen.getByRole('button', { name: 'Add comment' }));
    expect(toggle).toHaveBeenCalledTimes(1);

    anchor = anAnchor({ isActive: true });
    rerender(<NotebookCellComments cell={buildCell()} />);
    expect(screen.getByRole('button', { name: 'Hide comments' })).toHaveAttribute('aria-expanded', 'true');
  });

  it('has no button on a cell with comments, whose box is showing', () => {
    anchor = anAnchor({ count: 3 });

    render(<NotebookCellComments cell={buildCell()} />);

    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('still gives the boxes of a cell with comments an element to float beside', () => {
    const setElement = jest.fn();
    anchor = anAnchor({ count: 3, setElement });

    render(<NotebookCellComments cell={buildCell()} />);

    expect(setElement).toHaveBeenCalledWith(expect.any(HTMLElement));
  });

  it('attaches the anchor element callback to the strip beside the cell, which the box floats beside', () => {
    const setElement = jest.fn();
    anchor = anAnchor({ setElement });

    render(<NotebookCellComments cell={buildCell()} />);

    expect(setElement).toHaveBeenCalledWith(screen.getByRole('button', { name: 'Add comment' }).parentElement);
  });

  it('shows nothing on a cell without comments to someone who cannot comment', () => {
    anchor = anAnchor({ canWrite: false, count: 0 });

    render(<NotebookCellComments cell={buildCell()} />);

    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('keeps the button revealed while its box is open, and leaves it to the cell hover otherwise', () => {
    const { rerender } = render(<NotebookCellComments cell={buildCell()} />);
    const gutter = screen.getByRole('button', { name: 'Add comment' }).parentElement;
    expect(gutter).toHaveClass('notebook-cell-controls');
    expect(gutter).not.toHaveClass('notebook-cell-controls-pinned');

    anchor = anAnchor({ isActive: true });
    rerender(<NotebookCellComments cell={buildCell()} />);
    expect(screen.getByRole('button', { name: 'Hide comments' }).parentElement).toHaveClass(
      'notebook-cell-controls-pinned'
    );
  });

  it('shows nothing where comments are not available', () => {
    anchor = undefined;

    render(<NotebookCellComments cell={buildCell()} />);

    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });
});

describe('a cell with comments in its frame', () => {
  beforeEach(() => {
    registerComments({ Provider, useAnchor });
  });

  afterEach(() => {
    cleanup();
    jest.clearAllMocks();
  });

  function renderFrame() {
    return render(
      <DragDropContext onDragEnd={() => {}}>
        <Droppable droppableId="test">
          {(dropProvided) => (
            <div ref={dropProvided.innerRef} {...dropProvided.droppableProps}>
              <NotebookCellFrame cell={buildCollapsedCell()} index={0} isEditing />
            </div>
          )}
        </Droppable>
      </DragDropContext>
    );
  }

  const content = () => document.querySelector('.notebook-cell-content')!;

  it('makes its box the active one when the cell is clicked or focused', () => {
    anchor = anAnchor({ count: 2 });
    renderFrame();

    fireEvent.click(content());
    expect(activate).toHaveBeenCalledTimes(1);

    fireEvent.focusIn(content());
    expect(activate).toHaveBeenCalledTimes(2);
    expect(release).not.toHaveBeenCalled();
  });

  // Arrow keys and Tab into a panel or collapsed cell focus the frame itself, which the content never hears.
  const frame = () => content().parentElement!;

  it('makes its box the active one when the frame itself takes focus', () => {
    anchor = anAnchor({ count: 2 });
    renderFrame();

    act(() => frame().focus());

    expect(frame()).toHaveFocus();
    expect(activate).toHaveBeenCalledTimes(1);
    expect(release).not.toHaveBeenCalled();
  });

  it('lets go of the active box when the frame of a cell without comments takes focus', () => {
    anchor = anAnchor({ count: 0 });
    renderFrame();

    act(() => frame().focus());

    expect(release).toHaveBeenCalledTimes(1);
    expect(activate).not.toHaveBeenCalled();
  });

  it('lets go of the active box when a cell without comments is clicked, rather than opening one', () => {
    anchor = anAnchor({ count: 0 });
    renderFrame();

    fireEvent.click(content());

    expect(release).toHaveBeenCalledTimes(1);
    expect(activate).not.toHaveBeenCalled();
  });

  it('is not marked without comments, lightly with them, and strongly while its box is active', () => {
    anchor = anAnchor({ count: 0 });
    const { rerender } = renderFrame();
    const plain = content().className;

    anchor = anAnchor({ count: 2 });
    rerender(
      <DragDropContext onDragEnd={() => {}}>
        <Droppable droppableId="test">
          {(dropProvided) => (
            <div ref={dropProvided.innerRef} {...dropProvided.droppableProps}>
              <NotebookCellFrame cell={buildCollapsedCell()} index={0} isEditing />
            </div>
          )}
        </Droppable>
      </DragDropContext>
    );
    const present = content().className;

    anchor = anAnchor({ count: 2, isActive: true });
    cleanup();
    renderFrame();
    const active = content().className;

    expect(new Set([plain, present, active]).size).toBe(3);
  });
});

describe('CommentsProvider slot', () => {
  it('renders its children as they are on the PDF render route', () => {
    registerComments({ Provider, useAnchor });

    render(
      <CommentsProvider target={{ kind: 'Notebook', name: 'nb1' }}>
        <span>document</span>
      </CommentsProvider>,
      { historyOptions: { initialEntries: ['/notebooks/nb1/render'] } }
    );

    expect(screen.getByText('document')).toBeInTheDocument();
    expect(screen.queryByText(/provider for/)).not.toBeInTheDocument();
  });

  it('hands the target to the registered provider', () => {
    registerComments({ Provider, useAnchor });

    render(
      <CommentsProvider target={{ kind: 'Notebook', name: 'nb1' }}>
        <span>document</span>
      </CommentsProvider>
    );

    expect(screen.getByText('provider for Notebook nb1')).toBeInTheDocument();
    expect(screen.getByText('document')).toBeInTheDocument();
  });
});
