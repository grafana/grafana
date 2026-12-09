import { render, screen, waitFor } from 'test/test-utils';

import { store } from '@grafana/data';
import { contextSrv } from 'app/core/services/context_srv';

import { useNotebookPicker } from '../addPanel/useNotebookPicker';
import { createNotebook } from '../api/notebookResource';

import { NotebooksSidePanel } from './NotebooksSidePanel';
import { clearOpenSidePanelNotebook, getOpenSidePanelNotebook } from './openSidePanelNotebook';
import { SIDE_PANEL_NOTEBOOK_STORAGE_KEY } from './sidePanelEvents';

jest.mock('../addPanel/useNotebookPicker', () => ({
  useNotebookPicker: jest.fn(),
}));

jest.mock('../api/notebookResource', () => ({
  ...jest.requireActual('../api/notebookResource'),
  createNotebook: jest.fn(),
}));

jest.mock('../embed/NotebookView', () => {
  const { useNotebookSidebar } = jest.requireActual('../scene/NotebookSidebarContext');
  return {
    // Renders the title accessory (the notebook switcher) the way the real document header does.
    NotebookView: function MockNotebookView({ uid, enterEditMode }: { uid: string; enterEditMode?: boolean }) {
      const sidebar = useNotebookSidebar();
      return (
        <div>
          <div data-testid="notebook-view">{`${uid}:${String(enterEditMode)}`}</div>
          {sidebar?.titleAccessory}
        </div>
      );
    },
    // The blank notebook the sidebar opens on, with the switcher beside its title.
    BlankNotebookView: function MockBlankNotebookView({ title }: { title: string }) {
      const sidebar = useNotebookSidebar();
      return (
        <div>
          <div data-testid="blank-notebook-view">{title}</div>
          {sidebar?.titleAccessory}
        </div>
      );
    },
  };
});

const mockPicker = jest.mocked(useNotebookPicker);
const mockCreateNotebook = jest.mocked(createNotebook);

function setPicker(rows: Array<{ uid: string; title: string }>, overrides: Record<string, unknown> = {}) {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- only the fields the panel reads
  mockPicker.mockReturnValue({
    rows: rows.map((r) => ({
      tags: [],
      authorUid: '',
      authorName: 'Me',
      created: Date.UTC(2026, 0, 1),
      updated: Date.UTC(2026, 0, 1),
      ...r,
    })),
    searchQuery: '',
    setSearchQuery: jest.fn(),
    tagFilter: [],
    setTagFilter: jest.fn(),
    createdByMe: false,
    setCreatedByMe: jest.fn(),
    canFilterByMe: true,
    isFiltered: false,
    isLoading: false,
    isReloading: false,
    isTruncated: false,
    error: undefined,
    ...overrides,
  } as unknown as ReturnType<typeof useNotebookPicker>);
}

describe('NotebooksSidePanel', () => {
  beforeEach(() => {
    store.delete(SIDE_PANEL_NOTEBOOK_STORAGE_KEY);
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    setPicker([{ uid: 'nb-1', title: 'Latency investigation' }]);
  });

  afterEach(() => {
    jest.restoreAllMocks();
    clearOpenSidePanelNotebook();
  });

  /** The chooser is one step away now: the switcher's Browse all notebooks. */
  async function openChooser(user: ReturnType<typeof render>['user']) {
    await user.click(screen.getByRole('button', { name: 'Change notebook' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Browse all notebooks' }));
  }

  it('opens on a blank notebook, like a scratchpad', () => {
    render(<NotebooksSidePanel onClose={jest.fn()} />);

    expect(screen.getByTestId('blank-notebook-view')).toHaveTextContent(/^Notebook - \d{4}-\d{2}-\d{2}/);
    expect(screen.queryByTestId('notebook-view')).not.toBeInTheDocument();
  });

  it('opens the notebook that "Open in sidebar" asked for, once', () => {
    store.set(SIDE_PANEL_NOTEBOOK_STORAGE_KEY, 'nb-1');
    render(<NotebooksSidePanel onClose={jest.fn()} />);

    expect(screen.getByTestId('notebook-view')).toHaveTextContent('nb-1:true');
    expect(store.get(SIDE_PANEL_NOTEBOOK_STORAGE_KEY)).toBeUndefined();
  });

  it('starts another blank notebook from the switcher', async () => {
    store.set(SIDE_PANEL_NOTEBOOK_STORAGE_KEY, 'nb-1');
    const { user } = render(<NotebooksSidePanel onClose={jest.fn()} />);

    await user.click(screen.getByRole('button', { name: 'Change notebook' }));
    await user.click(await screen.findByRole('menuitem', { name: 'New notebook' }));

    expect(screen.getByTestId('blank-notebook-view')).toBeInTheDocument();
    expect(mockCreateNotebook).not.toHaveBeenCalled();
  });

  it('opens an existing notebook picked from the list, ready to edit', async () => {
    const { user } = render(<NotebooksSidePanel onClose={jest.fn()} />);
    await openChooser(user);

    await user.click(await screen.findByRole('radio', { name: 'Latency investigation' }));

    // The sidebar is always editable, like a scratchpad.
    expect(await screen.findByTestId('notebook-view')).toHaveTextContent('nb-1:true');
  });

  it('creates a notebook from the list and opens it in edit mode', async () => {
    const create = mockCreateNotebook.mockResolvedValue({
      uid: 'new-1',
      url: '/notebooks/new-1',
      generation: 1,
      resourceVersion: '1',
    });
    const { user } = render(<NotebooksSidePanel onClose={jest.fn()} />);
    await openChooser(user);

    await user.type(screen.getByLabelText('New notebook title'), 'Fresh');
    await user.click(screen.getByRole('button', { name: 'Create' }));

    await waitFor(() => expect(screen.getByTestId('notebook-view')).toHaveTextContent('new-1:true'));
    expect(create).toHaveBeenCalledWith(expect.objectContaining({ title: 'Fresh' }));
  });

  it('hides creation without the create permission', async () => {
    jest.spyOn(contextSrv, 'hasPermission').mockImplementation((action) => action !== 'notebooks:create');
    const { user } = render(<NotebooksSidePanel onClose={jest.fn()} />);
    await openChooser(user);

    expect(screen.queryByLabelText('New notebook title')).not.toBeInTheDocument();
    expect(screen.getByText('Latency investigation')).toBeInTheDocument();
  });

  describe('filters', () => {
    it('toggles the created-by-me filter', async () => {
      const setCreatedByMe = jest.fn();
      setPicker([{ uid: 'nb-1', title: 'Latency investigation' }], { setCreatedByMe });
      const { user } = render(<NotebooksSidePanel onClose={jest.fn()} />);
      await openChooser(user);

      await user.click(screen.getByLabelText('Created by me'));

      expect(setCreatedByMe).toHaveBeenCalledWith(true);
    });

    it('offers the tag filter, and hides created-by-me when the user is unknown', async () => {
      setPicker([{ uid: 'nb-1', title: 'Latency investigation' }], { canFilterByMe: false });
      const { user } = render(<NotebooksSidePanel onClose={jest.fn()} />);
      await openChooser(user);

      expect(screen.getByText('Filter by tag')).toBeInTheDocument();
      expect(screen.queryByLabelText('Created by me')).not.toBeInTheDocument();
    });
  });

  describe('open notebook signal', () => {
    it('is unset on a blank notebook and set once a saved one is open', async () => {
      const { user } = render(<NotebooksSidePanel onClose={jest.fn()} />);
      expect(getOpenSidePanelNotebook()).toBeUndefined();

      await openChooser(user);
      await user.click(await screen.findByRole('radio', { name: 'Latency investigation' }));

      await waitFor(() => expect(getOpenSidePanelNotebook()).toEqual(expect.objectContaining({ uid: 'nb-1' })));
    });

    it('clears when going back to the chooser', async () => {
      store.set(SIDE_PANEL_NOTEBOOK_STORAGE_KEY, 'nb-1');
      const { user } = render(<NotebooksSidePanel onClose={jest.fn()} />);
      await waitFor(() => expect(getOpenSidePanelNotebook()).toBeDefined());

      await openChooser(user);

      expect(getOpenSidePanelNotebook()).toBeUndefined();
    });

    it('clears when the panel unmounts, as when the sidebar closes', async () => {
      store.set(SIDE_PANEL_NOTEBOOK_STORAGE_KEY, 'nb-1');
      const { unmount } = render(<NotebooksSidePanel onClose={jest.fn()} />);
      await waitFor(() => expect(getOpenSidePanelNotebook()).toBeDefined());

      unmount();

      expect(getOpenSidePanelNotebook()).toBeUndefined();
    });
  });
});
