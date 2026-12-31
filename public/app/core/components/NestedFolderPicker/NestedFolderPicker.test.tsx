import { delay, http, HttpResponse } from 'msw';
import { createRef } from 'react';
import { act, fireEvent, render, screen, waitFor, within } from 'test/test-utils';

import { config, setBackendSrv } from '@grafana/runtime';
import { getCustomSearchHandler, PROVISIONING_API_BASE, searchRoute } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { folderHandlers, getFolderFixtures, setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { ManagerKind } from 'app/features/apiserver/types';
import { getPaginationPlaceholders } from 'app/features/browse-dashboards/state/utils';
import { resolveStarredFolders } from 'app/features/stars/folders';
import { useStarredItems } from 'app/features/stars/hooks';

import { NestedFolderPicker } from './NestedFolderPicker';
import { useFoldersQuery } from './useFoldersQuery';
import { useGetTeamFolders } from './useTeamOwnedFolder';
import { getCustomRootFolderItem } from './utils';

const [_, { folderA, folderB, folderC, folderA_folderA, folderA_folderB, folderA_folderC }] = getFolderFixtures();

setupMockServer();
setBackendSrv(backendSrv);

jest.mock('./useFoldersQuery', () => {
  const actual = jest.requireActual('./useFoldersQuery');
  return { ...actual, useFoldersQuery: jest.fn() };
});

jest.mock('./useTeamOwnedFolder', () => {
  const actual = jest.requireActual('./useTeamOwnedFolder');
  return {
    ...actual,
    useGetTeamFolders: jest.fn(),
  };
});

jest.mock('app/features/stars/hooks', () => ({
  ...jest.requireActual('app/features/stars/hooks'),
  useStarredItems: jest.fn(),
}));
jest.mock('app/features/stars/folders', () => ({
  ...jest.requireActual('app/features/stars/folders'),
  resolveStarredFolders: jest.fn(),
}));

// Finds one folder for the search "match", and nothing for any other search or for the folders under a parent
const matchSearchHandler = http.get(searchRoute, ({ request }) => {
  const isMatch = new URL(request.url).searchParams.get('query') === 'match';
  const hits = isMatch ? [{ resource: 'folders', name: 'matching-folder', title: 'Matching folder' }] : [];
  return HttpResponse.json({ hits, totalHits: hits.length });
});

describe('NestedFolderPicker', () => {
  const mockOnChange = jest.fn();
  const originalScrollIntoView = window.HTMLElement.prototype.scrollIntoView;
  const useGetTeamFoldersMock = useGetTeamFolders as jest.Mock;
  const useStarredItemsMock = useStarredItems as jest.Mock;
  const resolveStarredFoldersMock = resolveStarredFolders as jest.Mock;
  const useFoldersQueryMock = useFoldersQuery as jest.Mock;
  let originalProvisioningEnabled: boolean;

  beforeAll(() => {
    window.HTMLElement.prototype.scrollIntoView = function () {};
  });

  beforeEach(() => {
    originalProvisioningEnabled = config.provisioningEnabled;

    const { useFoldersQuery: realUseFoldersQuery } = jest.requireActual('./useFoldersQuery');
    useFoldersQueryMock.mockImplementation(realUseFoldersQuery);

    useGetTeamFoldersMock.mockReturnValue({
      foldersByTeam: [
        {
          team: { name: 'Team A', avatarUrl: 'https://example.com/avatar.png' },
          folders: [{ name: 'team-folder-1', title: 'Team Folder One' }],
        },
      ],
      isLoading: false,
      error: undefined,
    });

    // Nothing starred by default; tests that show the section seed it, so the rest don't resolve
    // starred folders asynchronously after their last assertion.
    useStarredItemsMock.mockReturnValue({ data: [], error: undefined });
  });

  afterAll(() => {
    window.HTMLElement.prototype.scrollIntoView = originalScrollIntoView;
  });

  afterEach(() => {
    config.provisioningEnabled = originalProvisioningEnabled;
    jest.resetAllMocks();
  });

  it('exposes the trigger ref again after closing the folder search', async () => {
    const triggerRef = createRef<HTMLButtonElement>();
    const { user } = render(<NestedFolderPicker triggerRef={triggerRef} onChange={mockOnChange} />);
    const button = await screen.findByRole('button', { name: 'Select folder' });
    expect(triggerRef.current).toBe(button);

    await user.click(button);

    const input = screen.getByRole('combobox');
    expect(input).toHaveFocus();
    expect(triggerRef.current).toBeNull();

    await user.keyboard('{Escape}');

    const restoredButton = await screen.findByRole('button', { name: 'Select folder' });
    expect(triggerRef.current).toBe(restoredButton);
    expect(restoredButton).toHaveFocus();
  });

  it('renders a button with the correct label when no folder is selected', async () => {
    render(<NestedFolderPicker onChange={mockOnChange} />);
    expect(await screen.findByRole('button', { name: 'Select folder' })).toBeInTheDocument();
  });

  it('renders a button with the correct label when a folder is selected', async () => {
    render(<NestedFolderPicker onChange={mockOnChange} value={folderA.item.uid} />);
    expect(
      await screen.findByRole('button', { name: `Select folder: ${folderA.item.title} currently selected` })
    ).toBeInTheDocument();
  });

  it('shows the badge of a selected plugin folder without its lock', async () => {
    const folder = folderHandlers.buildFolderResource({
      uid: folderA.item.uid,
      title: folderA.item.title,
      managedBy: ManagerKind.Plugin,
      managerId: 'my-app',
    });
    server.use(http.get(folderHandlers.FOLDER_BY_NAME, () => HttpResponse.json(folder)));

    render(<NestedFolderPicker onChange={mockOnChange} value={folderA.item.uid} />);

    const trigger = await screen.findByRole('button', {
      name: `Select folder: ${folderA.item.title} currently selected`,
    });
    expect(within(trigger).getByTestId('icon-exchange-alt')).toBeInTheDocument();
    expect(within(trigger).queryByTestId('icon-exchange-alt-lock')).not.toBeInTheDocument();
  });

  it('shows the lock of a selected folder in a read-only repository', async () => {
    config.provisioningEnabled = true;
    const folder = folderHandlers.buildFolderResource({
      uid: folderA.item.uid,
      title: folderA.item.title,
      managedBy: ManagerKind.Repo,
      managerId: 'repo-1',
    });
    const readOnlyRepository = { name: 'repo-1', title: 'My Repo', type: 'github', target: 'folder', workflows: [] };
    server.use(
      http.get(folderHandlers.FOLDER_BY_NAME, () => HttpResponse.json(folder)),
      http.get(`${PROVISIONING_API_BASE}/settings`, () => HttpResponse.json({ items: [readOnlyRepository] }))
    );

    render(<NestedFolderPicker onChange={mockOnChange} value={folderA.item.uid} />);

    const trigger = await screen.findByRole('button', {
      name: `Select folder: ${folderA.item.title} currently selected`,
    });
    expect(await within(trigger).findByTestId('icon-exchange-alt-lock')).toBeInTheDocument();
  });

  it('is disabled when the viewer has no access to the selected folder', async () => {
    server.use(
      http.get(folderHandlers.FOLDER_BY_NAME, () => HttpResponse.json({ message: 'Forbidden' }, { status: 403 }))
    );

    render(<NestedFolderPicker onChange={mockOnChange} value={folderA.item.uid} />);

    expect(await screen.findByRole('button', { name: 'Select folder' })).toBeDisabled();
  });

  it('clicking the button opens the folder picker', async () => {
    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);

    // Open the picker and wait for children to load
    const button = await screen.findByRole('button', { name: 'Select folder' });
    await user.click(button);
    await screen.findByLabelText(folderA.item.title);

    // Select folder button is no longer visible
    expect(screen.queryByRole('button', { name: 'Select folder' })).not.toBeInTheDocument();

    // Search input and folder tree are visible
    expect(screen.getByPlaceholderText('Search folders')).toBeInTheDocument();
    expect(screen.getByLabelText('Dashboards')).toBeInTheDocument();
    expect(screen.getByLabelText(folderA.item.title)).toBeInTheDocument();
    // expect(screen.getByLabelText(folderB.item.title)).toBeInTheDocument();
    expect(screen.getByLabelText(folderC.item.title)).toBeInTheDocument();
  });

  it('can select a folder from the picker', async () => {
    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);

    // Open the picker and wait for children to load
    const button = await screen.findByRole('button', { name: 'Select folder' });
    await user.click(button);
    await screen.findByLabelText(folderA.item.title);

    await user.click(screen.getByLabelText(folderA.item.title));
    expect(mockOnChange).toHaveBeenCalledWith(folderA.item.uid, folderA.item.title);
  });

  it('shows the repository badge on nested folder search results', async () => {
    config.provisioningEnabled = false;
    server.use(
      getCustomSearchHandler([
        {
          resource: 'folders',
          name: 'repo-root',
          title: 'Repo root',
          managedBy: { kind: 'repo', id: 'repo-1' },
        },
        {
          resource: 'folders',
          name: 'git-sync-child',
          title: 'Git Sync child',
          folder: 'repo-root',
          managedBy: { kind: 'repo', id: 'repo-1' },
        },
        { resource: 'folders', name: 'local-folder', title: 'Local folder' },
      ])
    );

    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));
    fireEvent.change(screen.getByPlaceholderText('Search folders'), { target: { value: 'folder' } });

    const managedRow = await screen.findByRole('treeitem', { name: 'Git Sync child' });
    const unmanagedRow = await screen.findByRole('treeitem', { name: 'Local folder' });

    expect(within(managedRow).getByTestId('icon-exchange-alt')).toBeInTheDocument();
    expect(within(managedRow).getByText('/Repo root')).toBeInTheDocument();
    expect(within(unmanagedRow).queryByTestId('icon-exchange-alt')).not.toBeInTheDocument();
  });

  it('can clear a selection if clearable is specified', async () => {
    const { user } = render(<NestedFolderPicker clearable value={folderA.item.uid} onChange={mockOnChange} />);

    await user.click(await screen.findByRole('button', { name: 'Clear selection' }));
    expect(mockOnChange).toHaveBeenCalledWith(undefined, undefined);
  });

  it('can select a folder from the picker with the keyboard', async () => {
    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
    const button = await screen.findByRole('button', { name: 'Select folder' });

    await user.click(button);

    // The team folders group, its folder, the root and the virtual "Shared with me" folder come first,
    // then the regular tree in server order; Folder C is its third row.
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}{ArrowDown}{ArrowDown}{ArrowDown}{Enter}');
    expect(mockOnChange).toHaveBeenCalledWith(folderC.item.uid, folderC.item.title);
  });

  it('keeps the keyboard focus in front of the folders that are still loading', async () => {
    useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
    useFoldersQueryMock.mockReturnValue({
      emptyFolders: new Set<string>(),
      items: [
        { isOpen: true, level: 0, item: { kind: 'folder', uid: '', title: 'Dashboards' } },
        { isOpen: false, level: 1, item: { kind: 'folder', uid: 'loaded', title: 'Loaded' } },
        ...getPaginationPlaceholders(2, 'general', 1),
      ],
      isLoading: true,
      error: undefined,
      requestNextPage: jest.fn(),
    });
    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));

    // The third press would move on to a placeholder, which no folder stands behind yet
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}{Enter}');
    expect(mockOnChange).toHaveBeenCalledWith('loaded', 'Loaded');
  });

  it('keeps the keyboard focus below the folders that are still loading above it', async () => {
    useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
    server.use(
      // Never answers for the children of Folder A, and leaves the rest to the default handler
      http.get(searchRoute, async ({ request }) => {
        if (new URL(request.url).searchParams.get('folder') === folderA.item.uid) {
          await delay('infinite');
        }
      })
    );
    const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));
    await screen.findByLabelText(folderA.item.title);

    // The root and the virtual "Shared with me" folder come first, so Folder B is the fourth row
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}{ArrowDown}');
    // Opening Folder A with the mouse puts placeholders for its children right above the focused folder
    fireEvent.mouseDown(screen.getByRole('button', { name: `Expand folder ${folderA.item.title}` }));

    // The press up would move on to a placeholder, which no folder stands behind yet
    await user.keyboard('{ArrowUp}{Enter}');
    expect(mockOnChange).toHaveBeenCalledWith(folderB.item.uid, folderB.item.title);
  });

  it('selects nothing and stays open when Enter is pressed before a row has the focus', async () => {
    // Drop the team section so the first row is the root, which Enter could select
    useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));
    await screen.findByLabelText(folderA.item.title);

    await user.keyboard('{Enter}');

    expect(screen.getByPlaceholderText('Search folders')).toBeInTheDocument();
    expect(mockOnChange).not.toHaveBeenCalled();
  });

  it('points assistive technology at a row only once that row has the focus', async () => {
    useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));
    const rootRow = await screen.findByRole('treeitem', { name: 'Dashboards' });
    const searchInput = screen.getByRole('combobox');

    expect(searchInput).not.toHaveAttribute('aria-activedescendant');

    await user.keyboard('{ArrowDown}');
    expect(searchInput).toHaveAttribute('aria-activedescendant', rootRow.id);
  });

  it('selects the first search result with Enter when the search before it found nothing', async () => {
    server.use(matchSearchHandler);
    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));
    const searchInput = screen.getByPlaceholderText('Search folders');

    fireEvent.change(searchInput, { target: { value: 'nothing' } });
    expect(await screen.findByText('No folders found')).toBeInTheDocument();

    fireEvent.change(searchInput, { target: { value: 'match' } });
    expect(await screen.findByLabelText('Matching folder')).toBeInTheDocument();
    await user.keyboard('{Enter}');

    expect(mockOnChange).toHaveBeenCalledWith('matching-folder', 'Matching folder');
  });

  it('leaves no row with the focus when the search is cleared', async () => {
    // Drop the team section so the first row is the root, which Enter could select
    useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
    server.use(matchSearchHandler);
    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));
    const searchInput = screen.getByPlaceholderText('Search folders');
    fireEvent.change(searchInput, { target: { value: 'match' } });
    await screen.findByLabelText('Matching folder');

    fireEvent.change(searchInput, { target: { value: '' } });
    await screen.findByLabelText('Dashboards');
    await user.keyboard('{Enter}');

    expect(screen.getByPlaceholderText('Search folders')).toBeInTheDocument();
    expect(mockOnChange).not.toHaveBeenCalled();
  });

  it('leaves no row with the focus when the picker is opened again after a search', async () => {
    // Drop the team section so the first row is the root, which Enter could select
    useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
    server.use(matchSearchHandler);
    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));
    fireEvent.change(screen.getByPlaceholderText('Search folders'), { target: { value: 'match' } });
    await screen.findByLabelText('Matching folder');
    await user.keyboard('{Escape}');

    await user.click(await screen.findByRole('button', { name: 'Select folder' }));
    await screen.findByLabelText('Dashboards');
    await user.keyboard('{Enter}');

    expect(screen.getByPlaceholderText('Search folders')).toBeInTheDocument();
    expect(mockOnChange).not.toHaveBeenCalled();
  });

  it('keeps the focus on its folder and the list in place while the folder above it loads its children', async () => {
    useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
    let answerChildren = () => {};
    const childrenAnswered = new Promise<void>((resolve) => {
      answerChildren = resolve;
    });
    server.use(
      // Holds back the children of Folder A, then leaves the answer to the default handler
      http.get(searchRoute, async ({ request }) => {
        if (new URL(request.url).searchParams.get('folder') === folderA.item.uid) {
          await childrenAnswered;
        }
      })
    );
    const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));
    await screen.findByLabelText(folderA.item.title);

    // The root and the virtual "Shared with me" folder come first, so Folder B is the fourth row
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}{ArrowDown}');
    // Opening Folder A with the mouse puts placeholders for its children between it and the focused folder
    fireEvent.mouseDown(screen.getByRole('button', { name: `Expand folder ${folderA.item.title}` }));
    // The list stays where the user is looking instead of following the focused folder down
    expect(screen.getByLabelText(folderA.item.title)).toBeInTheDocument();
    answerChildren();
    expect(await screen.findByLabelText(folderA_folderA.item.title)).toBeInTheDocument();

    await user.keyboard('{Enter}');
    expect(mockOnChange).toHaveBeenCalledWith(folderB.item.uid, folderB.item.title);
  });

  it('starts from the first row again when the focused row goes away, even if that row comes back', async () => {
    useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
    const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));
    await screen.findByLabelText(folderA.item.title);

    // Open Folder A, the third row, and move to its second child
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}{ArrowRight}');
    await screen.findByLabelText(folderA_folderB.item.title);
    await user.keyboard('{ArrowDown}{ArrowDown}');
    // Closing the folder with the mouse takes away the row that has the focus
    fireEvent.mouseDown(screen.getByRole('button', { name: `Collapse folder ${folderA.item.title}` }));

    await user.keyboard('{Enter}');
    expect(screen.getByPlaceholderText('Search folders')).toBeInTheDocument();
    expect(mockOnChange).not.toHaveBeenCalled();

    // Opening the folder again brings the row back, without the focus
    fireEvent.mouseDown(screen.getByRole('button', { name: `Expand folder ${folderA.item.title}` }));
    expect(screen.getByLabelText(folderA_folderB.item.title)).toBeInTheDocument();
    await user.keyboard('{Enter}');
    expect(mockOnChange).not.toHaveBeenCalled();

    await user.keyboard('{ArrowDown}{Enter}');
    expect(mockOnChange).toHaveBeenCalledWith('', 'Dashboards');
  });

  it('scrolls the list along with the focus, which loads the next page', async () => {
    useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
    const folders = Array.from({ length: 60 }, (_, index) => ({
      resource: 'folders',
      name: `folder-${index}`,
      title: `Folder ${String(index).padStart(2, '0')}`,
      folder: 'general',
    }));
    server.use(getCustomSearchHandler(folders));
    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));
    await screen.findByLabelText('Folder 00');

    // Down to the last folder of the first page, past the root and the virtual "Shared with me" folder
    await user.keyboard('{ArrowDown}'.repeat(52));
    expect(await screen.findByLabelText('Folder 50')).toBeInTheDocument();

    await user.keyboard('{ArrowDown}{ArrowDown}{Enter}');
    expect(mockOnChange).toHaveBeenCalledWith('folder-51', 'Folder 51');
  });

  it('keeps loading pages until it reaches a folder the filter lets through', async () => {
    const hidden = Array.from({ length: 50 }, (_, index) => ({
      resource: 'folders',
      name: `hidden-${index}`,
      title: `Hidden ${index}`,
      folder: 'general',
    }));
    server.use(
      getCustomSearchHandler([...hidden, { resource: 'folders', name: 'shown', title: 'Shown', folder: 'general' }])
    );
    const { user } = render(
      <NestedFolderPicker onChange={mockOnChange} folderFilter={(folder) => !folder.title.startsWith('Hidden')} />
    );
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));

    // The whole first page is filtered out, which leaves the rows on screen as they were
    expect(await screen.findByLabelText('Shown')).toBeInTheDocument();
  });

  it('shows the root folder by default', async () => {
    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);

    // Open the picker and wait for children to load
    const button = await screen.findByRole('button', { name: 'Select folder' });
    await user.click(button);
    await screen.findByLabelText(folderA.item.title);

    await user.click(screen.getByLabelText('Dashboards'));
    expect(mockOnChange).toHaveBeenCalledWith('', 'Dashboards');
  });

  it('hides the root folder if the prop says so', async () => {
    const { user } = render(<NestedFolderPicker showRootFolder={false} onChange={mockOnChange} />);

    // Open the picker and wait for children to load
    const button = await screen.findByRole('button', { name: 'Select folder' });
    await user.click(button);
    await screen.findByLabelText(folderA.item.title);

    expect(screen.queryByLabelText('Dashboards')).not.toBeInTheDocument();
  });

  it('hides folders specified by UID', async () => {
    const { user } = render(<NestedFolderPicker excludeUIDs={[folderC.item.uid]} onChange={mockOnChange} />);

    // Open the picker and wait for children to load
    const button = await screen.findByRole('button', { name: 'Select folder' });
    await user.click(button);
    await screen.findByLabelText(folderA.item.title);

    expect(screen.queryByLabelText(folderC.item.title)).not.toBeInTheDocument();
  });

  it('applies the folder filter while browsing and keeps the owning root selectable', async () => {
    const rootFolderItem = getCustomRootFolderItem({
      title: 'Infra dashboards',
      managedBy: ManagerKind.Repo,
      managerId: 'infra-dashboards',
      uid: '',
    });
    const ownedFolder = {
      isOpen: false,
      level: 1,
      item: {
        kind: 'folder' as const,
        uid: 'net-core',
        title: 'Network core',
        managedBy: ManagerKind.Repo,
        managerId: 'infra-dashboards',
      },
    };
    const otherRepositoryFolder = {
      isOpen: false,
      level: 1,
      item: {
        kind: 'folder' as const,
        uid: 'billing',
        title: 'Billing',
        managedBy: ManagerKind.Repo,
        managerId: 'finance-dashboards',
      },
    };
    useFoldersQueryMock.mockReturnValue({
      emptyFolders: new Set<string>(),
      items: [
        rootFolderItem,
        ownedFolder,
        otherRepositoryFolder,
        { isOpen: false, level: 1, item: { kind: 'folder', uid: 'local', title: 'Local' } },
        {
          isOpen: false,
          level: 1,
          disabled: true,
          item: { kind: 'folder', uid: 'sharedwithme', title: 'Shared with me' },
        },
      ],
      isLoading: false,
      error: undefined,
      requestNextPage: jest.fn(),
    });
    const folderFilter = (folder: { managedBy?: ManagerKind; managerId?: string }) =>
      folder.managedBy === ManagerKind.Repo && folder.managerId === 'infra-dashboards';

    const { user } = render(
      <NestedFolderPicker rootFolderItem={rootFolderItem} folderFilter={folderFilter} onChange={mockOnChange} />
    );

    await user.click(await screen.findByRole('button', { name: 'Select folder' }));

    expect(screen.getByLabelText('Network core')).toBeInTheDocument();
    expect(screen.queryByLabelText('Billing')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Local')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Team folders')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Starred folders')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Shared with me')).not.toBeInTheDocument();

    await user.click(screen.getByLabelText('Infra dashboards'));
    expect(mockOnChange).toHaveBeenCalledWith('', 'Infra dashboards');
  });

  it('labels a selected custom root with its own title', async () => {
    config.provisioningEnabled = false;
    const rootFolderItem = getCustomRootFolderItem({
      title: 'Infra dashboards',
      managedBy: ManagerKind.Repo,
      managerId: 'infra-dashboards',
      uid: '',
    });

    render(<NestedFolderPicker value="" rootFolderItem={rootFolderItem} onChange={mockOnChange} />);

    expect(
      await screen.findByRole('button', { name: 'Select folder: Infra dashboards currently selected' })
    ).toBeInTheDocument();
  });

  it('applies the folder filter to typed search results', async () => {
    config.provisioningEnabled = false;
    server.use(
      getCustomSearchHandler([
        {
          resource: 'folders',
          name: 'active-repo-folder',
          title: 'Active repository folder',
          managedBy: { kind: 'repo', id: 'folderless-repo' },
        },
        {
          resource: 'folders',
          name: 'other-repo-folder',
          title: 'Other repository folder',
          managedBy: { kind: 'repo', id: 'other-repo' },
        },
        { resource: 'folders', name: 'unmanaged-folder', title: 'Unmanaged folder' },
      ])
    );

    const folderFilter = (folder: { managedBy?: ManagerKind; managerId?: string }) =>
      folder.managedBy === ManagerKind.Repo && folder.managerId === 'folderless-repo';
    const { user } = render(<NestedFolderPicker folderFilter={folderFilter} onChange={mockOnChange} />);

    await user.click(await screen.findByRole('button', { name: 'Select folder' }));
    fireEvent.change(screen.getByPlaceholderText('Search folders'), { target: { value: 'repository' } });

    expect(await screen.findByLabelText('Active repository folder')).toBeInTheDocument();
    expect(screen.queryByLabelText('Other repository folder')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Unmanaged folder')).not.toBeInTheDocument();
  });

  it('keeps the team and starred sections for a local move and hides their managed children', async () => {
    useGetTeamFoldersMock.mockReturnValue({
      foldersByTeam: [
        {
          team: { name: 'Team A' },
          folders: [
            { name: 'team-local', title: 'Team local' },
            {
              name: 'team-managed',
              title: 'Team managed',
              managedBy: { kind: ManagerKind.Repo, id: 'infra-dashboards' },
            },
          ],
        },
      ],
      isLoading: false,
      error: undefined,
    });
    useStarredItemsMock.mockReturnValue({ data: ['starred-local', 'starred-managed'], error: undefined });
    resolveStarredFoldersMock.mockResolvedValue([
      { kind: 'folder', uid: 'starred-local', title: 'Starred local' },
      {
        kind: 'folder',
        uid: 'starred-managed',
        title: 'Starred managed',
        managedBy: ManagerKind.Repo,
        managerId: 'infra-dashboards',
      },
    ]);
    useFoldersQueryMock.mockReturnValue({
      emptyFolders: new Set<string>(),
      items: [{ isOpen: true, level: 0, item: { kind: 'folder', uid: '', title: 'Dashboards' } }],
      isLoading: false,
      error: undefined,
      requestNextPage: jest.fn(),
    });
    const folderFilter = (folder: { managedBy?: ManagerKind }) => folder.managedBy !== ManagerKind.Repo;

    const { user } = render(<NestedFolderPicker folderFilter={folderFilter} onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));

    expect(await screen.findByLabelText('Team folders')).toBeInTheDocument();
    expect(screen.getByLabelText('Team local')).toBeInTheDocument();
    expect(screen.queryByLabelText('Team managed')).not.toBeInTheDocument();
    expect(await screen.findByLabelText('Starred folders')).toBeInTheDocument();
    expect(screen.getByLabelText('Starred local')).toBeInTheDocument();
    expect(screen.queryByLabelText('Starred managed')).not.toBeInTheDocument();
  });

  it('by default only shows items the user can edit', async () => {
    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);

    const button = await screen.findByRole('button', { name: 'Select folder' });
    await user.click(button);
    await screen.findByLabelText(folderA.item.title);

    expect(screen.queryByLabelText(folderB.item.title)).not.toBeInTheDocument(); // folderB is not editable
    expect(screen.getByLabelText(folderC.item.title)).toBeInTheDocument(); // but folderC is
  });

  it('shows items the user can view, with the prop', async () => {
    const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);

    const button = await screen.findByRole('button', { name: 'Select folder' });
    await user.click(button);
    await screen.findByLabelText(folderA.item.title);

    expect(screen.getByLabelText(folderB.item.title)).toBeInTheDocument();
    expect(screen.getByLabelText(folderC.item.title)).toBeInTheDocument();
  });

  it('can expand and collapse a folder to show its children', async () => {
    // Drop the team section so Folder A's children stay inside the virtualized window.
    useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
    const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);

    // Open the picker and wait for children to load
    const button = await screen.findByRole('button', { name: 'Select folder' });
    await user.click(button);
    await screen.findByLabelText(folderA.item.title);

    // Expand Folder A
    // Note: we need to use mouseDown here because userEvent's click event doesn't get prevented correctly
    fireEvent.mouseDown(screen.getByRole('button', { name: `Expand folder ${folderA.item.title}` }));

    // Folder A's children are visible
    expect(await screen.findByLabelText(folderA_folderA.item.title)).toBeInTheDocument();
    expect(await screen.findByLabelText(folderA_folderB.item.title)).toBeInTheDocument();

    // Collapse Folder A
    // Note: we need to use mouseDown here because userEvent's click event doesn't get prevented correctly
    fireEvent.mouseDown(screen.getByRole('button', { name: `Collapse folder ${folderA.item.title}` }));
    expect(screen.queryByLabelText(folderA_folderA.item.title)).not.toBeInTheDocument();
    expect(screen.queryByLabelText(folderA_folderB.item.title)).not.toBeInTheDocument();

    // Expand Folder A again
    // Note: we need to use mouseDown here because userEvent's click event doesn't get prevented correctly
    fireEvent.mouseDown(screen.getByRole('button', { name: `Expand folder ${folderA.item.title}` }));

    // Select the first child
    await user.click(screen.getByLabelText(folderA_folderA.item.title));
    expect(mockOnChange).toHaveBeenCalledWith(folderA_folderA.item.uid, folderA_folderA.item.title);
  });

  it('can expand and collapse a folder to show its children with the keyboard', async () => {
    // Drop the team section so Folder A's children stay inside the virtualized window.
    useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
    const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);
    const button = await screen.findByRole('button', { name: 'Select folder' });

    await user.click(button);
    await screen.findByLabelText(folderA.item.title);

    // The root and the virtual "Shared with me" folder come first, then the tree in server order; Folder A is the
    // third row.
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}{ArrowRight}');

    // Folder A's children are visible
    expect(await screen.findByLabelText(folderA_folderA.item.title)).toBeInTheDocument();
    expect(await screen.findByLabelText(folderA_folderB.item.title)).toBeInTheDocument();
    expect(await screen.findByLabelText(folderA_folderC.item.title)).toBeInTheDocument();

    // Collapse Folder A
    await user.keyboard('{ArrowLeft}');
    expect(screen.queryByLabelText(folderA_folderA.item.title)).not.toBeInTheDocument();
    expect(screen.queryByLabelText(folderA_folderB.item.title)).not.toBeInTheDocument();

    // Expand Folder A again
    await user.keyboard('{ArrowRight}');

    // Select the first child
    await user.keyboard('{ArrowDown}{Enter}');
    expect(mockOnChange).toHaveBeenCalledWith(folderA_folderA.item.uid, folderA_folderA.item.title);
  });

  it('shows an error when folder browsing fails', async () => {
    useFoldersQueryMock.mockReturnValue({
      emptyFolders: new Set<string>(),
      items: [],
      isLoading: false,
      error: new Error('Failed to load folders'),
      requestNextPage: jest.fn(),
    });

    const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
    await user.click(await screen.findByRole('button', { name: 'Select folder' }));

    expect(await screen.findByText('Error loading some folders')).toBeInTheDocument();
    expect(screen.getByText('Failed to load folders')).toBeInTheDocument();
  });

  describe('team folders', () => {
    it('shows team folders', async () => {
      const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));

      expect(await screen.findByLabelText('Team folders')).toBeInTheDocument();
      expect(await screen.findByLabelText('Team Folder One')).toBeInTheDocument();
    });

    it('shows an error when team folders fail to load', async () => {
      useGetTeamFoldersMock.mockReturnValue({
        foldersByTeam: [],
        isLoading: false,
        error: new Error('Team folders failed'),
      });

      const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));

      expect(await screen.findByText('Error loading team folders')).toBeInTheDocument();
      expect(await screen.findByText('Team folders failed')).toBeInTheDocument();
      expect(await screen.findByLabelText('Dashboards')).toBeInTheDocument();
      expect(await screen.findByLabelText(folderA.item.title)).toBeInTheDocument();
      expect(screen.queryByLabelText('Team folders')).not.toBeInTheDocument();
    });

    it('shows team folders at top level when root folder is hidden', async () => {
      const { user } = render(<NestedFolderPicker showRootFolder={false} onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));

      const teamFolders = await screen.findByLabelText('Team folders');
      const topLevelFolder = await screen.findByLabelText(folderA.item.title);

      expect(screen.queryByLabelText('Dashboards')).not.toBeInTheDocument();
      expect(teamFolders).toBeInTheDocument();
      expect(await screen.findByLabelText('Team Folder One')).toBeInTheDocument();
      expect(teamFolders.getAttribute('aria-level')).toBe(topLevelFolder.getAttribute('aria-level'));
    });

    it('does not auto-select a team folder when root is selected and shown', () => {
      render(<NestedFolderPicker value="" onChange={mockOnChange} />);

      expect(mockOnChange).not.toHaveBeenCalled();
    });

    it('does auto-select a team folder when root is selected but hidden', () => {
      render(<NestedFolderPicker value="" showRootFolder={false} onChange={mockOnChange} />);

      expect(mockOnChange).toHaveBeenCalled();
    });

    it('does not auto-select a team folder when no value', () => {
      render(<NestedFolderPicker onChange={mockOnChange} />);

      expect(mockOnChange).not.toHaveBeenCalled();
    });

    it('hides team folders when rootFolderUID is set', async () => {
      const { user } = render(<NestedFolderPicker rootFolderUID="my-repo" onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));

      expect(screen.queryByLabelText('Team folders')).not.toBeInTheDocument();
      expect(screen.queryByLabelText('Team Folder One')).not.toBeInTheDocument();
    });

    it('expands a team folder in place and leaves its row in the tree closed', async () => {
      useGetTeamFoldersMock.mockReturnValue({
        foldersByTeam: [{ team: { name: 'Team A' }, folders: [{ name: folderA.item.uid, title: folderA.item.title }] }],
        isLoading: false,
        error: undefined,
      });
      const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));
      await waitFor(() => expect(screen.getAllByRole('treeitem', { name: folderA.item.title })).toHaveLength(2));

      // The team row comes first.
      const [teamRow] = screen.getAllByRole('treeitem', { name: folderA.item.title });
      // Note: we need to use mouseDown here because userEvent's click event doesn't get prevented correctly
      fireEvent.mouseDown(within(teamRow).getByRole('button', { name: `Expand folder ${folderA.item.title}` }));

      const child = await screen.findByRole('treeitem', { name: folderA_folderA.item.title });
      const rows = screen.getAllByRole('treeitem');
      expect(rows.slice(rows.indexOf(teamRow) + 1, rows.indexOf(teamRow) + 4)).toContain(child);
      expect(Number(child.getAttribute('aria-level'))).toBe(Number(teamRow.getAttribute('aria-level')) + 1);

      // Closing the section brings the folder's row in the tree into the list's window.
      fireEvent.mouseDown(screen.getByRole('button', { name: 'Collapse folder Team folders' }));
      expect(await screen.findByRole('treeitem', { name: folderA.item.title })).toHaveAttribute(
        'aria-expanded',
        'false'
      );
      expect(screen.queryByRole('treeitem', { name: folderA_folderA.item.title })).not.toBeInTheDocument();

      fireEvent.mouseDown(screen.getByRole('button', { name: 'Expand folder Team folders' }));
      fireEvent.mouseDown(await screen.findByRole('button', { name: `Collapse folder ${folderA.item.title}` }));
      expect(screen.queryByRole('treeitem', { name: folderA_folderA.item.title })).not.toBeInTheDocument();
    });

    it('keeps the open state of a subfolder under a team folder apart from the tree', async () => {
      useGetTeamFoldersMock.mockReturnValue({
        foldersByTeam: [{ team: { name: 'Team A' }, folders: [{ name: folderA.item.uid, title: folderA.item.title }] }],
        isLoading: false,
        error: undefined,
      });
      const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));
      await waitFor(() => expect(screen.getAllByRole('treeitem', { name: folderA.item.title })).toHaveLength(2));

      const [teamRow] = screen.getAllByRole('treeitem', { name: folderA.item.title });
      fireEvent.mouseDown(within(teamRow).getByRole('button', { name: `Expand folder ${folderA.item.title}` }));
      const teamChild = await screen.findByRole('treeitem', { name: folderA_folderB.item.title });
      fireEvent.mouseDown(
        within(teamChild).getByRole('button', { name: `Expand folder ${folderA_folderB.item.title}` })
      );
      await waitFor(() =>
        expect(screen.getByRole('treeitem', { name: folderA_folderB.item.title })).toHaveAttribute(
          'aria-expanded',
          'true'
        )
      );

      fireEvent.mouseDown(screen.getByRole('button', { name: 'Collapse folder Team folders' }));
      fireEvent.mouseDown(await screen.findByRole('button', { name: `Expand folder ${folderA.item.title}` }));
      expect(await screen.findByRole('treeitem', { name: folderA_folderB.item.title })).toHaveAttribute(
        'aria-expanded',
        'false'
      );
    });
  });

  // Folder stars come from the collections API, so the section renders on either folder tree.
  describe('starred folders', () => {
    beforeEach(() => {
      useStarredItemsMock.mockReturnValue({ data: ['starred-folder-1'], error: undefined });
      resolveStarredFoldersMock.mockResolvedValue([
        { kind: 'folder', uid: 'starred-folder-1', title: 'Starred Folder One' },
      ]);
    });

    it('shows the starred folders virtual root with its selectable children', async () => {
      const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));

      const starredContainer = await screen.findByLabelText('Starred folders');
      const starredChild = await screen.findByLabelText('Starred Folder One');

      expect(starredContainer).toBeInTheDocument();
      expect(starredChild).toBeInTheDocument();
      // The starred children sit one level below the virtual root container.
      expect(Number(starredChild.getAttribute('aria-level'))).toBe(
        Number(starredContainer.getAttribute('aria-level')) + 1
      );
    });

    it('selects the real folder UID when a starred child is picked', async () => {
      const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));

      await user.click(await screen.findByLabelText('Starred Folder One'));

      expect(mockOnChange).toHaveBeenCalledWith('starred-folder-1', 'Starred Folder One');
    });

    it('forwards the picker permission to starred folder resolution', async () => {
      const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));

      await waitFor(() => expect(resolveStarredFoldersMock).toHaveBeenCalledWith(['starred-folder-1'], 'view'));
    });

    it('defaults to edit permission when no permission prop is set', async () => {
      const { user } = render(<NestedFolderPicker onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));

      await waitFor(() => expect(resolveStarredFoldersMock).toHaveBeenCalledWith(['starred-folder-1'], 'edit'));
    });

    it('expands and collapses a starred folder in place with the keyboard', async () => {
      useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
      useStarredItemsMock.mockReturnValue({ data: [folderA.item.uid], error: undefined });
      resolveStarredFoldersMock.mockResolvedValue([
        { kind: 'folder', uid: folderA.item.uid, title: folderA.item.title },
      ]);
      const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));
      await waitFor(() => expect(screen.getAllByRole('treeitem', { name: folderA.item.title })).toHaveLength(2));

      // "Starred folders" is the first row and its folder the second.
      await user.keyboard('{ArrowDown}{ArrowDown}{ArrowRight}');

      const child = await screen.findByRole('treeitem', { name: folderA_folderA.item.title });
      const [starredRow] = screen.getAllByRole('treeitem', { name: folderA.item.title });
      expect(starredRow).toHaveAttribute('aria-expanded', 'true');
      expect(Number(child.getAttribute('aria-level'))).toBe(Number(starredRow.getAttribute('aria-level')) + 1);

      await user.keyboard('{ArrowLeft}');
      expect(screen.queryByRole('treeitem', { name: folderA_folderA.item.title })).not.toBeInTheDocument();
      expect(starredRow).toHaveAttribute('aria-expanded', 'false');
    });

    it('points an open starred folder at the subfolders listed under it', async () => {
      useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
      useStarredItemsMock.mockReturnValue({ data: [folderA.item.uid], error: undefined });
      resolveStarredFoldersMock.mockResolvedValue([
        { kind: 'folder', uid: folderA.item.uid, title: folderA.item.title },
      ]);
      const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));
      await waitFor(() => expect(screen.getAllByRole('treeitem', { name: folderA.item.title })).toHaveLength(2));

      const [starredRow] = screen.getAllByRole('treeitem', { name: folderA.item.title });
      fireEvent.mouseDown(within(starredRow).getByRole('button', { name: `Expand folder ${folderA.item.title}` }));
      await screen.findByRole('treeitem', { name: folderA_folderA.item.title });

      const subfolderIds = [folderA_folderA, folderA_folderB, folderA_folderC].map(
        (folder) => screen.getByRole('treeitem', { name: folder.item.title }).id
      );
      expect(starredRow.getAttribute('aria-owns')?.split(' ').sort()).toEqual(subfolderIds.sort());
    });

    it('gives each listed copy of a folder its own row id', async () => {
      useGetTeamFoldersMock.mockReturnValue({
        foldersByTeam: [{ team: { name: 'Team A' }, folders: [{ name: folderA.item.uid, title: folderA.item.title }] }],
        isLoading: false,
        error: undefined,
      });
      useStarredItemsMock.mockReturnValue({ data: [folderA.item.uid], error: undefined });
      resolveStarredFoldersMock.mockResolvedValue([
        { kind: 'folder', uid: folderA.item.uid, title: folderA.item.title },
      ]);
      const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));
      await screen.findByRole('treeitem', { name: 'Starred folders' });

      const [teamRow] = screen.getAllByRole('treeitem', { name: folderA.item.title });
      fireEvent.mouseDown(within(teamRow).getByRole('button', { name: `Expand folder ${folderA.item.title}` }));
      await screen.findByRole('treeitem', { name: folderA_folderA.item.title });
      // The list reuses row elements by position, so look the starred row up again once the team row has opened.
      const [, starredRow] = screen.getAllByRole('treeitem', { name: folderA.item.title });
      fireEvent.mouseDown(within(starredRow).getByRole('button', { name: `Expand folder ${folderA.item.title}` }));
      await waitFor(() =>
        expect(screen.getAllByRole('treeitem', { name: folderA_folderA.item.title })).toHaveLength(2)
      );

      const rows = screen.getAllByRole('treeitem');
      const ids = rows.map((row) => row.id);
      expect(new Set(ids).size).toBe(ids.length);

      const starredChild = rows[rows.indexOf(starredRow) + 1];
      await user.keyboard('{ArrowDown}'.repeat(rows.indexOf(starredChild) + 1));
      const activeId = screen.getByRole('combobox').getAttribute('aria-activedescendant');
      expect(document.getElementById(activeId ?? '')).toBe(starredChild);
    });

    it('keeps a starred subfolder apart from its copy under its starred parent', async () => {
      useGetTeamFoldersMock.mockReturnValue({ foldersByTeam: [], isLoading: false, error: undefined });
      useStarredItemsMock.mockReturnValue({ data: [folderA.item.uid, folderA_folderA.item.uid], error: undefined });
      resolveStarredFoldersMock.mockResolvedValue([
        { kind: 'folder', uid: folderA.item.uid, title: folderA.item.title },
        { kind: 'folder', uid: folderA_folderA.item.uid, title: folderA_folderA.item.title },
      ]);
      const { user } = render(<NestedFolderPicker permission="view" onChange={mockOnChange} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));
      await screen.findByRole('treeitem', { name: folderA_folderA.item.title });

      const [starredParent] = screen.getAllByRole('treeitem', { name: folderA.item.title });
      fireEvent.mouseDown(within(starredParent).getByRole('button', { name: `Expand folder ${folderA.item.title}` }));
      await waitFor(() =>
        expect(screen.getAllByRole('treeitem', { name: folderA_folderA.item.title })).toHaveLength(2)
      );

      // The copy under the starred parent comes first.
      const [nested] = screen.getAllByRole('treeitem', { name: folderA_folderA.item.title });
      fireEvent.mouseDown(within(nested).getByRole('button', { name: `Expand folder ${folderA_folderA.item.title}` }));
      await waitFor(() =>
        expect(screen.getAllByRole('treeitem', { name: folderA_folderA.item.title })[0]).toHaveAttribute(
          'aria-expanded',
          'true'
        )
      );
      const [, starredEntry] = screen.getAllByRole('treeitem', { name: folderA_folderA.item.title });
      expect(starredEntry).toHaveAttribute('aria-expanded', 'false');

      const ids = screen.getAllByRole('treeitem').map((row) => row.id);
      expect(new Set(ids).size).toBe(ids.length);
    });
  });

  describe('read only folders', () => {
    const readOnlyFlags = { 'grafana.folderPickerFolderEditAccess': true };

    afterEach(async () => {
      await act(async () => {
        setTestFlags();
      });
    });

    beforeEach(() => {
      // The shared handler ignores `include`, so answer as the server would
      server.use(
        getCustomSearchHandler([
          { resource: 'folders', name: folderA.item.uid, title: folderA.item.title, field: { canCreate: true } },
          { resource: 'folders', name: folderC.item.uid, title: folderC.item.title, field: { canCreate: false } },
        ])
      );
    });

    it('shows folders the user cannot pick as read only, and does not select them', async () => {
      setTestFlags(readOnlyFlags);
      const { user } = render(<NestedFolderPicker onChange={mockOnChange} permission="create" />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));

      const readOnlyRow = await screen.findByRole('treeitem', { name: new RegExp(folderC.item.title) });
      expect(within(readOnlyRow).getByRole('img', { name: 'Read only' })).toBeInTheDocument();
      expect(readOnlyRow).toHaveAttribute('aria-disabled', 'true');

      await user.click(within(readOnlyRow).getByText(folderC.item.title));
      expect(mockOnChange).not.toHaveBeenCalled();

      const editableRow = screen.getByRole('treeitem', { name: folderA.item.title });
      expect(within(editableRow).queryByRole('img', { name: 'Read only' })).not.toBeInTheDocument();
      await user.click(within(editableRow).getByText(folderA.item.title));
      expect(mockOnChange).toHaveBeenCalledWith(folderA.item.uid, folderA.item.title);
    });

    it('does not select a read only folder with the keyboard', async () => {
      setTestFlags(readOnlyFlags);
      const { user } = render(<NestedFolderPicker onChange={mockOnChange} permission="create" />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));

      const readOnlyRow = await screen.findByRole('treeitem', { name: new RegExp(folderC.item.title) });
      const input = screen.getByRole('combobox');
      for (let i = 0; i < 20 && input.getAttribute('aria-activedescendant') !== readOnlyRow.id; i++) {
        await user.keyboard('{ArrowDown}');
      }
      expect(input).toHaveAttribute('aria-activedescendant', readOnlyRow.id);

      await user.keyboard('{Enter}');
      expect(mockOnChange).not.toHaveBeenCalled();
    });

    it('filters browse and typed search on create permission, and leaves read only folders out of typed search', async () => {
      setTestFlags(readOnlyFlags);
      const requests: URLSearchParams[] = [];
      // A server without include support filters by the requested permission and never sets canCreate
      server.use(
        http.get(searchRoute, ({ request }) => {
          const params = new URL(request.url).searchParams;
          requests.push(params);
          const hits = [{ resource: 'folders', name: folderA.item.uid, title: folderA.item.title }];
          if (!params.has('permission')) {
            hits.push({ resource: 'folders', name: folderC.item.uid, title: folderC.item.title });
          }
          return HttpResponse.json({ totalHits: hits.length, hits });
        })
      );
      const { user } = render(<NestedFolderPicker onChange={mockOnChange} permission="create" />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));
      expect(await screen.findByLabelText(folderA.item.title)).toBeInTheDocument();
      expect(screen.queryByLabelText(folderC.item.title)).not.toBeInTheDocument();

      fireEvent.change(screen.getByPlaceholderText('Search folders'), { target: { value: 'Folder' } });
      await waitFor(() => expect(requests.some((params) => params.get('query') === 'Folder')).toBe(true));

      for (const params of requests) {
        const isTypedSearch = params.has('query');
        expect(params.get('permission')).toBe('create');
        expect(params.get('include')).toBe(isTypedSearch ? null : 'pathToCreatable');
      }
    });

    it('lets the user expand a read only folder and pick a folder inside it', async () => {
      setTestFlags(readOnlyFlags);
      server.use(
        http.get(searchRoute, ({ request }) => {
          const parent = new URL(request.url).searchParams.get('folder');
          const hits =
            parent === folderA.item.uid
              ? [
                  {
                    resource: 'folders',
                    name: folderA_folderA.item.uid,
                    title: folderA_folderA.item.title,
                    folder: folderA.item.uid,
                    field: { canCreate: true },
                  },
                ]
              : [
                  {
                    resource: 'folders',
                    name: folderA.item.uid,
                    title: folderA.item.title,
                    field: { canCreate: false },
                  },
                ];
          return HttpResponse.json({ totalHits: hits.length, hits });
        })
      );
      const { user } = render(<NestedFolderPicker onChange={mockOnChange} permission="create" />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));

      const readOnlyRow = await screen.findByRole('treeitem', { name: new RegExp(folderA.item.title) });
      expect(readOnlyRow).toHaveAttribute('aria-disabled', 'true');
      fireEvent.mouseDown(screen.getByRole('button', { name: `Expand folder ${folderA.item.title}` }));

      await user.click(await screen.findByLabelText(folderA_folderA.item.title));
      expect(mockOnChange).toHaveBeenCalledWith(folderA_folderA.item.uid, folderA_folderA.item.title);
    });

    it.each<{
      name: string;
      flags: Parameters<typeof setTestFlags>[0];
      permission: 'edit' | 'create';
      sent: 'edit' | 'create';
    }>([
      { name: 'the feature flag is off', flags: {}, permission: 'create', sent: 'create' },
      { name: 'the picker does not opt in', flags: readOnlyFlags, permission: 'edit', sent: 'edit' },
    ])('does not show read only folders when $name', async ({ flags, permission, sent }) => {
      setTestFlags(flags);
      const requests: URLSearchParams[] = [];
      server.use(
        http.get(searchRoute, ({ request }) => {
          requests.push(new URL(request.url).searchParams);
          const hits = [
            { resource: 'folders', name: folderA.item.uid, title: folderA.item.title, field: { canCreate: false } },
          ];
          return HttpResponse.json({ totalHits: hits.length, hits });
        })
      );
      const { user } = render(<NestedFolderPicker onChange={mockOnChange} permission={permission} />);
      await user.click(await screen.findByRole('button', { name: 'Select folder' }));

      expect(await screen.findByLabelText(folderA.item.title)).toBeInTheDocument();
      expect(screen.queryByRole('img', { name: 'Read only' })).not.toBeInTheDocument();
      expect(requests.length).toBeGreaterThan(0);
      for (const params of requests) {
        expect(params.get('permission')).toBe(sent);
        expect(params.has('include')).toBe(false);
      }
    });
  });
});
