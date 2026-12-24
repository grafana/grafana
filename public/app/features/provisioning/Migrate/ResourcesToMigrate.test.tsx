import { render, screen } from 'test/test-utils';

import { CORE_KINDS } from 'app/core/kinds/coreKinds';

import { ResourcesToMigrate } from './ResourcesToMigrate';
import { type FolderRow } from './hooks/useMigrationData';
import { type FolderWarning, attachUnsupported } from './unsupported';

const folders: FolderRow[] = [
  {
    uid: 'team-a',
    title: 'Team A',
    path: [],
    resourceCount: 2,
    directResources: [
      { uid: 'd1', title: 'Dashboard One', kind: CORE_KINDS.dashboard },
      { uid: 'd2', title: 'Dashboard Two', kind: CORE_KINDS.dashboard },
    ],
  },
];

function setup(overrides: Partial<React.ComponentProps<typeof ResourcesToMigrate>> = {}) {
  const props = {
    folders,
    selectedFolderUids: new Set<string>(),
    selectedCount: 0,
    allSelected: false,
    onSetFoldersSelected: jest.fn(),
    onMigrateSelected: jest.fn(),
    submitDisabled: false,
    canMigrate: true,
    connectAction: <button>Connect a repository</button>,
    ...overrides,
  };
  return { props, ...render(<ResourcesToMigrate {...props} />) };
}

describe('ResourcesToMigrate', () => {
  it('lists the folders it is given', () => {
    setup();

    expect(screen.getByText('Resources to migrate')).toBeInTheDocument();
    expect(screen.getByText('Team A')).toBeInTheDocument();
    expect(screen.getByText('Showing 1–1 of 1 folder')).toBeInTheDocument();
  });

  it('shows the ancestor path breadcrumb for a nested folder', () => {
    setup({
      folders: [{ ...folders[0], path: ['Parent', 'Child'] }],
    });

    expect(screen.getByText('Parent / Child')).toBeInTheDocument();
    // The folder's own title still renders separately below the breadcrumb.
    expect(screen.getByText('Team A')).toBeInTheDocument();
  });

  it('omits the breadcrumb for a root-level folder', () => {
    setup();

    // Team A has an empty path, so the breadcrumb line (folder titles joined by
    // " / ") is never rendered. Match the separator with its surrounding spaces
    // so unrelated slashes elsewhere in the UI can't trip this assertion.
    expect(screen.queryByText(/ \/ /)).not.toBeInTheDocument();
  });

  it('expands a folder to reveal its resources', async () => {
    const { user } = setup();

    expect(screen.queryByText('Dashboard One')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /expand team a/i }));

    expect(screen.getByText('Dashboard One')).toBeInTheDocument();
    expect(screen.getByText('Dashboard Two')).toBeInTheDocument();
  });

  it('toggles a folder selection through the callback', async () => {
    const { props, user } = setup();

    await user.click(screen.getByRole('checkbox', { name: /select folder team a/i }));

    expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['team-a'], true);
  });

  it('deselects a selected folder when it is clicked again', async () => {
    const { props, user } = setup({ selectedFolderUids: new Set(['team-a']) });

    await user.click(screen.getByRole('checkbox', { name: /select folder team a/i }));

    expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['team-a'], false);
  });

  describe('folder tree', () => {
    // Users (no resources) > SomeUser (1) > SomeUser Sub (1)
    const hierarchy: FolderRow[] = [
      {
        uid: 'someuser',
        title: 'SomeUser',
        path: ['Users'],
        parentUid: 'users',
        resourceCount: 1,
        directResources: [{ uid: 'f1', title: 'SomeUser Board', kind: CORE_KINDS.dashboard }],
      },
      {
        uid: 'someuser-sub',
        title: 'SomeUser Sub',
        path: ['Users', 'SomeUser'],
        parentUid: 'someuser',
        resourceCount: 1,
        directResources: [{ uid: 'fs1', title: 'Sub Board', kind: CORE_KINDS.dashboard }],
      },
    ];
    const containers: FolderRow[] = [{ uid: 'users', title: 'Users', path: [], resourceCount: 0, directResources: [] }];

    it('nests subfolders under their parent, including resource-less ancestors', async () => {
      const { user } = setup({ folders: hierarchy, containers });

      expect(screen.getByText('Users')).toBeInTheDocument();
      expect(screen.queryByText('SomeUser')).not.toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: /expand users/i }));
      expect(screen.getByText('SomeUser')).toBeInTheDocument();
      expect(screen.queryByText('SomeUser Sub')).not.toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: /expand someuser$/i }));
      expect(screen.getByText('SomeUser Sub')).toBeInTheDocument();
    });

    it('selecting a folder also selects every folder beneath it', async () => {
      const { props, user } = setup({ folders: hierarchy, containers });
      await user.click(screen.getByRole('button', { name: /expand users/i }));

      await user.click(screen.getByRole('checkbox', { name: /select folder someuser$/i }));

      expect(props.onSetFoldersSelected).toHaveBeenCalledTimes(1);
      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['someuser', 'someuser-sub'], true);
    });

    it('deselecting a folder also deselects every folder beneath it', async () => {
      const { props, user } = setup({
        folders: hierarchy,
        containers,
        selectedFolderUids: new Set(['someuser', 'someuser-sub']),
      });
      await user.click(screen.getByRole('button', { name: /expand users/i }));

      await user.click(screen.getByRole('checkbox', { name: /select folder someuser$/i }));

      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['someuser', 'someuser-sub'], false);
    });

    it('selecting a resource-less top-level folder selects it and everything under it', async () => {
      const { props, user } = setup({ folders: hierarchy, containers });

      await user.click(screen.getByRole('checkbox', { name: /select folder users/i }));

      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['users', 'someuser', 'someuser-sub'], true);
    });

    it('ticks a resource-less folder only when it is selected itself', () => {
      const { unmount } = setup({
        folders: hierarchy,
        containers,
        selectedFolderUids: new Set(['someuser', 'someuser-sub']),
      });
      expect(screen.getByRole('checkbox', { name: /select folder users/i })).not.toBeChecked();
      unmount();

      setup({ folders: hierarchy, containers, selectedFolderUids: new Set(['users']) });
      expect(screen.getByRole('checkbox', { name: /select folder users/i })).toBeChecked();
    });

    it('keeps the folders under a selected folder ticked and disabled', async () => {
      const { user } = setup({
        folders: hierarchy,
        containers,
        selectedFolderUids: new Set(['users', 'someuser', 'someuser-sub']),
      });
      await user.click(screen.getByRole('button', { name: /expand users/i }));
      await user.click(screen.getByRole('button', { name: /expand someuser$/i }));

      expect(screen.getByRole('checkbox', { name: /select folder users/i })).toBeEnabled();
      for (const name of [/select folder someuser$/i, /select folder someuser sub/i]) {
        const checkbox = screen.getByRole('checkbox', { name });
        expect(checkbox).toBeChecked();
        expect(checkbox).toBeDisabled();
      }
    });

    it('explains why a folder cannot be cleared and what to do instead', async () => {
      const { user } = setup({
        folders: hierarchy,
        containers,
        selectedFolderUids: new Set(['users', 'someuser', 'someuser-sub']),
      });
      await user.click(screen.getByRole('button', { name: /expand users/i }));

      const checkbox = screen.getByRole('checkbox', { name: /select folder someuser$/i });
      await user.hover(checkbox.closest('label') ?? checkbox);

      expect(await screen.findByText(/Users is selected, so this folder migrates with it/)).toBeInTheDocument();
      expect(screen.getByText(/clear Users and select this folder/)).toBeInTheDocument();
    });

    it('makes the explanation of a locked folder reachable by keyboard', async () => {
      const { user } = setup({
        folders: hierarchy,
        containers,
        selectedFolderUids: new Set(['someuser', 'someuser-sub']),
      });
      await user.click(screen.getByRole('button', { name: /expand users/i }));
      await user.click(screen.getByRole('button', { name: /expand someuser$/i }));

      const group = screen.getByRole('group', { name: /SomeUser is selected, so this folder migrates with it/ });

      expect(group).toHaveAttribute('tabindex', '0');
    });

    it('clears the selected folder above a folder when select-all is cleared during a search', async () => {
      const { props, user } = setup({
        folders: hierarchy,
        containers,
        selectedFolderUids: new Set(['someuser', 'someuser-sub']),
      });

      // Only SomeUser Sub matches, and it is selected through SomeUser.
      await user.type(screen.getByPlaceholderText(/search folders and resources/i), 'sub board');
      expect(screen.getByRole('checkbox', { name: /select all/i })).toBeChecked();
      await user.click(screen.getByRole('checkbox', { name: /select all/i }));

      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['someuser', 'someuser-sub'], false);
    });

    it('names the topmost selected folder in the explanation', async () => {
      const { user } = setup({
        folders: hierarchy,
        containers,
        selectedFolderUids: new Set(['someuser', 'someuser-sub']),
      });
      await user.click(screen.getByRole('button', { name: /expand users/i }));
      await user.click(screen.getByRole('button', { name: /expand someuser$/i }));

      const checkbox = screen.getByRole('checkbox', { name: /select folder someuser sub/i });
      await user.hover(checkbox.closest('label') ?? checkbox);

      expect(await screen.findByText(/SomeUser is selected, so this folder migrates with it/)).toBeInTheDocument();
    });

    it('lets a subfolder be selected on its own when its parent is not selected', async () => {
      const { props, user } = setup({ folders: hierarchy, containers });
      await user.click(screen.getByRole('button', { name: /expand users/i }));
      await user.click(screen.getByRole('button', { name: /expand someuser$/i }));

      const sub = screen.getByRole('checkbox', { name: /select folder someuser sub/i });
      expect(sub).toBeEnabled();
      await user.click(sub);

      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['someuser-sub'], true);
    });

    it('reaches subfolders that a search is hiding', async () => {
      const { props, user } = setup({ folders: hierarchy, containers });

      // Only SomeUser matches "someuser board"; its subfolder is not shown.
      await user.type(screen.getByPlaceholderText(/search folders and resources/i), 'someuser board');
      await user.click(screen.getByRole('checkbox', { name: /select folder someuser$/i }));

      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['someuser', 'someuser-sub'], true);
    });

    it('does not tick a folder because its subfolder is selected', async () => {
      const { user } = setup({ folders: hierarchy, containers, selectedFolderUids: new Set(['someuser-sub']) });

      await user.click(screen.getByRole('button', { name: /expand users/i }));

      expect(screen.getByRole('checkbox', { name: /select folder someuser$/i })).not.toBeChecked();
    });

    it('shows a folder under a selected folder as ticked even when it is missing from the selection', async () => {
      const { user } = setup({ folders: hierarchy, containers, selectedFolderUids: new Set(['someuser']) });

      await user.click(screen.getByRole('button', { name: /expand users/i }));
      await user.click(screen.getByRole('button', { name: /expand someuser$/i }));

      expect(screen.getByRole('checkbox', { name: /select folder someuser$/i })).toBeChecked();
      expect(screen.getByRole('checkbox', { name: /select folder someuser sub/i })).toBeChecked();
    });

    it('select-all picks every folder, at any depth', async () => {
      const { props, user } = setup({ folders: hierarchy, containers });

      await user.click(screen.getByRole('checkbox', { name: /select all/i }));

      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['users', 'someuser', 'someuser-sub'], true);
    });

    it('keeps a folder closed when only its title matches, and lets the user open it', async () => {
      const { user } = setup({ folders: hierarchy, containers });

      await user.type(screen.getByPlaceholderText(/search folders and resources/i), 'users');

      expect(screen.getByText('Users')).toBeInTheDocument();
      expect(screen.queryByText('SomeUser')).not.toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: /expand users/i }));
      expect(screen.getByText('SomeUser')).toBeInTheDocument();
    });

    it('opens a folder to show a resource that matches the search', async () => {
      const { user } = setup({ folders: hierarchy, containers });

      await user.type(screen.getByPlaceholderText(/search folders and resources/i), 'someuser board');

      expect(screen.getByText('SomeUser Board')).toBeInTheDocument();
      // The matching folder's subfolder doesn't match, so it stays closed.
      expect(screen.queryByText('Sub Board')).not.toBeInTheDocument();
    });

    it('lets the user collapse a folder that is open because of the search', async () => {
      const { user } = setup({ folders: hierarchy, containers });

      await user.type(screen.getByPlaceholderText(/search folders and resources/i), 'sub board');
      expect(screen.getByText('Sub Board')).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: /collapse someuser sub/i }));
      expect(screen.queryByText('Sub Board')).not.toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: /expand someuser sub/i }));
      expect(screen.getByText('Sub Board')).toBeInTheDocument();
    });

    it('leaves select-all unchecked when one of several nested folders is selected', () => {
      setup({ folders: hierarchy, containers, selectedFolderUids: new Set(['someuser']) });

      const selectAll = screen.getByRole<HTMLInputElement>('checkbox', { name: /select all/i });
      expect(selectAll).not.toBeChecked();
      expect(selectAll.indeterminate).toBe(false);
    });

    it('expands the tree to show a nested match while searching', async () => {
      const { user } = setup({ folders: hierarchy, containers });
      const input = screen.getByPlaceholderText(/search folders and resources/i);

      await user.type(input, 'sub board');

      expect(screen.getByText('Users')).toBeInTheDocument();
      expect(screen.getByText('SomeUser Sub')).toBeInTheDocument();
      expect(screen.getByText('Sub Board')).toBeInTheDocument();

      await user.clear(input);

      expect(screen.queryByText('SomeUser')).not.toBeInTheDocument();
    });

    it('keeps select-all to the folders that match the search, not the path to them', async () => {
      const { props, user } = setup({ folders: hierarchy, containers });

      await user.type(screen.getByPlaceholderText(/search folders and resources/i), 'sub board');
      await user.click(screen.getByRole('checkbox', { name: /select all/i }));

      // SomeUser is on screen only as a path to the match, so it stays out.
      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['someuser-sub'], true);
    });
  });

  it('select-all toggles only the currently visible (filtered) folders', async () => {
    const { props, user } = setup();

    await user.click(screen.getByRole('checkbox', { name: /select all/i }));

    expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['team-a'], true);
  });

  it('disables the migrate button when the selection cannot be submitted', () => {
    setup({ selectedCount: 0, submitDisabled: true });

    expect(screen.getByRole('button', { name: /migrate selected \(0\)/i })).toBeDisabled();
  });

  it('shows "Migrate selected (N)" for a partial selection', async () => {
    const { props, user } = setup({ selectedCount: 1 });

    const button = screen.getByRole('button', { name: /migrate selected \(1\)/i });
    expect(button).toBeEnabled();

    await user.click(button);
    expect(props.onMigrateSelected).toHaveBeenCalled();
  });

  it('shows "Migrate all (N)" when everything is selected', () => {
    setup({ selectedCount: 1, allSelected: true });

    expect(screen.getByRole('button', { name: /migrate all \(1\)/i })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /migrate selected/i })).not.toBeInTheDocument();
  });

  it('checks the select-all box (not indeterminate) when every visible folder is selected', () => {
    setup({ selectedFolderUids: new Set(['team-a']) });

    const selectAll = screen.getByRole<HTMLInputElement>('checkbox', { name: /select all/i });
    expect(selectAll).toBeChecked();
    expect(selectAll.indeterminate).toBe(false);
  });

  it('shows the connect action instead of a dead migrate button when migration is not possible', () => {
    setup({
      selectedCount: 1,
      canMigrate: false,
      connectAction: <button>Connect a repository</button>,
    });

    expect(screen.getByRole('button', { name: /connect a repository/i })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /migrate selected/i })).not.toBeInTheDocument();
  });

  it('renders the all-managed empty state when there are no folders to migrate', () => {
    setup({ folders: [] });

    expect(screen.getByText('All supported resources are already managed by Git.')).toBeInTheDocument();
    // The "Showing …" range footer is hidden when nothing matches, so it never
    // reads "0–0 of 0" under the empty state.
    expect(screen.queryByText(/showing/i)).not.toBeInTheDocument();
  });

  describe('folder-less kinds grouped under a synthetic folder', () => {
    // Playlists aren't folder-scoped; the caller groups them under a synthetic
    // "Playlists" folder, which the table renders like any other folder.
    const withPlaylists: FolderRow[] = [
      ...folders,
      {
        uid: '__playlists__',
        title: 'Playlists',
        path: [],
        resourceCount: 2,
        directResources: [
          { uid: 'p1', title: 'Morning rotation', kind: CORE_KINDS.playlist },
          { uid: 'p2', title: 'Ops wall', kind: CORE_KINDS.playlist },
        ],
      },
    ];

    it('renders the synthetic folder and reveals its resources when expanded', async () => {
      const { user } = setup({ folders: withPlaylists });

      expect(screen.getByText('Playlists')).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: /expand playlists/i }));
      expect(screen.getByText('Morning rotation')).toBeInTheDocument();
      expect(screen.getByText('Ops wall')).toBeInTheDocument();
    });

    it('shows a resource inside the synthetic folder without a checkbox of its own', async () => {
      const { user } = setup({ folders: withPlaylists });

      await user.click(screen.getByRole('button', { name: /expand playlists/i }));

      expect(screen.getByText('Morning rotation')).toBeInTheDocument();
      expect(screen.queryByRole('checkbox', { name: 'Morning rotation' })).not.toBeInTheDocument();
    });

    it('select-all spans every visible folder, synthetic included', async () => {
      const { props, user } = setup({ folders: withPlaylists });

      await user.click(screen.getByRole('checkbox', { name: /select all/i }));

      // Order follows the default count-desc sort; the two folders tie on count
      // (2 each), so they fall back to title order ("Playlists" before "Team A").
      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['__playlists__', 'team-a'], true);
    });
  });

  describe('pagination', () => {
    // 25 folders with descending resource counts so the default count-desc sort
    // keeps them in creation order (Folder 0 first), making page contents
    // predictable.
    const manyFolders: FolderRow[] = Array.from({ length: 25 }, (_, i) => ({
      uid: `folder-${i}`,
      title: `Folder ${i}`,
      path: [],
      resourceCount: 25 - i,
      directResources: [{ uid: `r-${i}`, title: `Resource ${i}`, kind: CORE_KINDS.dashboard }],
    }));

    it('paginates when there are more folders than a page holds', () => {
      setup({ folders: manyFolders });

      // First page shows the first 10 folders only.
      expect(screen.getByText('Folder 0')).toBeInTheDocument();
      expect(screen.getByText('Folder 9')).toBeInTheDocument();
      expect(screen.queryByText('Folder 10')).not.toBeInTheDocument();

      // 25 folders / 10 per page => 3 pages; the footer reports the visible page
      // range against the full matching count.
      expect(screen.getByText('Showing 1–10 of 25 folders')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: '3' })).toBeInTheDocument();
    });

    it('navigates to another page', async () => {
      const { user } = setup({ folders: manyFolders });

      await user.click(screen.getByRole('button', { name: '2' }));

      expect(screen.getByText('Folder 10')).toBeInTheDocument();
      expect(screen.queryByText('Folder 0')).not.toBeInTheDocument();
      // Footer tracks the page range, not just page 1.
      expect(screen.getByText('Showing 11–20 of 25 folders')).toBeInTheDocument();
    });

    it('jumps back to the first page when the sort changes', async () => {
      const { user } = setup({ folders: manyFolders });

      await user.click(screen.getByRole('button', { name: '2' }));
      // Under the default count-desc sort, page 2 holds Folder 10–19.
      expect(screen.getByText('Folder 10')).toBeInTheDocument();

      // Switch to "Fewest resources" (count-asc). Folder 24 has the fewest, so
      // it heads the list — visible only if we're back on page 1, proving the
      // sort change reset the page rather than leaving us stranded on page 2.
      const sort = screen.getByRole('combobox');
      await user.click(sort);
      await user.keyboard('{ArrowDown}{Enter}');

      expect(screen.getByText('Folder 24')).toBeInTheDocument();
      expect(screen.queryByText('Folder 10')).not.toBeInTheDocument();
    });

    it('does not render pagination for a single page of folders', () => {
      setup({ folders: manyFolders.slice(0, 10) });

      expect(screen.queryByRole('button', { name: '2' })).not.toBeInTheDocument();
    });

    it('jumps back to the first page when the search changes', async () => {
      const { user } = setup({ folders: manyFolders });

      await user.click(screen.getByRole('button', { name: '2' }));
      expect(screen.getByText('Folder 19')).toBeInTheDocument();

      // 'Folder 1' still matches 11 folders (Folder 1 + Folder 10–19), so the
      // result stays multi-page — page 2 is still offered. The view must land on
      // page 1 (Folder 1 shown, the last match Folder 19 pushed to page 2)
      // rather than clinging to the previous page.
      await user.type(screen.getByPlaceholderText(/search folders and resources/i), 'Folder 1');
      expect(screen.getByText('Folder 1')).toBeInTheDocument();
      expect(screen.queryByText('Folder 19')).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: '2' })).toBeInTheDocument();
    });

    it('select-all still spans every filtered folder across pages', async () => {
      const { props, user } = setup({ folders: manyFolders });

      await user.click(screen.getByRole('checkbox', { name: /select all/i }));

      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(
        manyFolders.map((f) => f.uid),
        true
      );
    });
  });

  describe('search, sort and expansion', () => {
    const twoFolders: FolderRow[] = [
      {
        uid: 'alpha',
        title: 'Alpha',
        path: [],
        resourceCount: 2,
        directResources: [
          { uid: 'a1', title: 'Alpha One', kind: CORE_KINDS.dashboard },
          { uid: 'a2', title: 'Alpha Two', kind: CORE_KINDS.dashboard },
        ],
      },
      {
        uid: 'beta',
        title: 'Beta',
        path: [],
        resourceCount: 5,
        directResources: [{ uid: 'b1', title: 'Beta One', kind: CORE_KINDS.dashboard }],
      },
    ];

    const folderTitleOrder = () => screen.getAllByText(/^(Alpha|Beta)$/).map((el) => el.textContent);

    it('filters by folder title and by resource title', async () => {
      const { user } = setup({ folders: twoFolders });
      const input = screen.getByPlaceholderText(/search folders and resources/i);

      await user.type(input, 'Alpha');
      expect(screen.getByText('Alpha')).toBeInTheDocument();
      expect(screen.queryByText('Beta')).not.toBeInTheDocument();

      await user.clear(input);
      await user.type(input, 'Beta One'); // matches a dashboard inside the Beta folder
      expect(screen.getByText('Beta')).toBeInTheDocument();
      expect(screen.queryByText('Alpha')).not.toBeInTheDocument();
    });

    it('finds names that contain regex characters such as a hyphen', async () => {
      const hyphenated: FolderRow[] = [
        {
          uid: 'grace',
          title: 'grace',
          path: [],
          resourceCount: 1,
          directResources: [{ uid: 'g1', title: 'grace-1', kind: CORE_KINDS.dashboard }],
        },
      ];
      const { user } = setup({ folders: hyphenated });

      await user.type(screen.getByPlaceholderText(/search folders and resources/i), 'grace-1');

      expect(screen.getByText('grace')).toBeInTheDocument();
      expect(screen.getByText('grace-1')).toBeInTheDocument();
    });

    it('defaults to most-resources-first ordering', () => {
      setup({ folders: twoFolders });

      // Default sort key is count-desc: Beta (5) before Alpha (2).
      expect(folderTitleOrder()).toEqual(['Beta', 'Alpha']);
    });

    it('collapses an expanded folder', async () => {
      const { user } = setup();

      await user.click(screen.getByRole('button', { name: /expand team a/i }));
      expect(screen.getByText('Dashboard One')).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: /collapse team a/i }));
      expect(screen.queryByText('Dashboard One')).not.toBeInTheDocument();
    });

    it('re-sorts when the sort control changes', async () => {
      const { user } = setup({ folders: twoFolders });

      // Default count-desc puts Beta (5) before Alpha (2); switching to A–Z flips it.
      expect(folderTitleOrder()).toEqual(['Beta', 'Alpha']);

      // The sort control is the only combobox in this panel. Navigate to the
      // "Fewest resources" option (count-asc) with the keyboard — the menu is
      // virtualized, so keyboard selection is more reliable than clicking.
      const sort = screen.getByRole('combobox');
      await user.click(sort);
      await user.keyboard('{ArrowDown}{Enter}');

      // count-asc puts Alpha (2) before Beta (5), flipping the default order.
      expect(folderTitleOrder()).toEqual(['Alpha', 'Beta']);
    });

    it('leaves select-all plain unchecked when only some visible folders are selected', () => {
      setup({ folders: twoFolders, selectedFolderUids: new Set(['alpha']) });

      const selectAll = screen.getByRole<HTMLInputElement>('checkbox', { name: /select all/i });
      expect(selectAll).not.toBeChecked();
      expect(selectAll.indeterminate).toBe(false);
    });

    it('scopes select-all to the filtered folders when a search is active', async () => {
      const { props, user } = setup({ folders: twoFolders });

      await user.type(screen.getByPlaceholderText(/search folders and resources/i), 'Alpha');
      await user.click(screen.getByRole('checkbox', { name: /select all/i }));

      // Only the visible (matching) folder is toggled, not Beta.
      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['alpha'], true);
    });

    it('shows a folder’s resources without checkboxes, so only the folder can be selected', async () => {
      const { user } = setup({ selectedFolderUids: new Set(['team-a']) });

      await user.click(screen.getByRole('button', { name: /expand team a/i }));

      expect(screen.getByText('Dashboard One')).toBeInTheDocument();
      expect(screen.queryByRole('checkbox', { name: 'Dashboard One' })).not.toBeInTheDocument();
      expect(screen.getByRole('checkbox', { name: /select folder team a/i })).toBeChecked();
    });
  });

  describe('folders with unsupported resources', () => {
    // Parent (1) > Child A (1, holds an alert rule), Child B (1)
    const tree: FolderRow[] = [
      {
        uid: 'parent',
        title: 'Parent',
        path: [],
        resourceCount: 1,
        directResources: [{ uid: 'p1', title: 'Parent Board', kind: CORE_KINDS.dashboard }],
      },
      {
        uid: 'child-a',
        title: 'Child A',
        path: ['Parent'],
        parentUid: 'parent',
        resourceCount: 1,
        directResources: [{ uid: 'a1', title: 'A Board', kind: CORE_KINDS.dashboard }],
      },
      {
        uid: 'child-b',
        title: 'Child B',
        path: ['Parent'],
        parentUid: 'parent',
        resourceCount: 1,
        directResources: [{ uid: 'b1', title: 'B Board', kind: CORE_KINDS.dashboard }],
      },
      {
        uid: 'other',
        title: 'Other',
        path: [],
        resourceCount: 1,
        directResources: [{ uid: 'o1', title: 'Other Board', kind: CORE_KINDS.dashboard }],
      },
    ];
    const warnings = new Map<string, FolderWarning>([
      ['child-a', 'unsupported'],
      ['parent', 'unsupported'],
      ['child-b', 'parent'],
    ]);
    // Only Child A holds an alert rule itself. Parent is flagged because of it.
    const ownUnsupported = new Map([['child-a', { total: 1, byKind: [{ key: 'alertrules' as const, count: 1 }] }]]);

    // The warning and the folder's own unsupported resources are properties of each folder row.
    const warnedTree = attachUnsupported(tree, warnings, ownUnsupported);

    async function setupWarned(overrides: Partial<React.ComponentProps<typeof ResourcesToMigrate>> = {}) {
      const result = setup({ folders: warnedTree, ...overrides });
      await result.user.click(screen.getByRole('button', { name: /expand parent$/i }));
      return result;
    }

    it('labels a folder that holds unsupported resources, and its parent', async () => {
      await setupWarned();

      expect(screen.getAllByText('Contains unsupported resources')).toHaveLength(2);
    });

    it('labels a clean subfolder under a folder that holds unsupported resources', async () => {
      await setupWarned();

      expect(screen.getByText('Parent contains unsupported resources')).toBeInTheDocument();
    });

    it('keeps every folder selectable, warning or not', async () => {
      const { props, user } = await setupWarned();

      for (const name of [/select folder parent$/i, /select folder child a/i, /select folder child b/i]) {
        expect(screen.getByRole('checkbox', { name })).toBeEnabled();
      }

      await user.click(screen.getByRole('checkbox', { name: /select folder child a/i }));
      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['child-a'], true);
    });

    it('ticking a folder with a warning selects everything beneath it', async () => {
      const { props, user } = await setupWarned();

      await user.click(screen.getByRole('checkbox', { name: /select folder parent$/i }));

      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(['parent', 'child-a', 'child-b'], true);
    });

    it('lists the unsupported resources only next to the folder that holds them', async () => {
      const { user } = await setupWarned();
      await user.click(screen.getByRole('button', { name: /expand child a/i }));

      expect(screen.getByText('1 alert rule')).toBeInTheDocument();
      expect(screen.getByText('Not supported')).toBeInTheDocument();
    });

    it('select-all includes the folders with warnings', async () => {
      const { props, user } = await setupWarned();

      await user.click(screen.getByRole('checkbox', { name: /select all/i }));

      expect(props.onSetFoldersSelected).toHaveBeenCalledWith(
        expect.arrayContaining(['parent', 'child-a', 'child-b', 'other']),
        true
      );
    });
  });
});
