import { HttpResponse, http } from 'msw';
import { render, screen } from 'test/test-utils';

import { config } from '@grafana/runtime';
import { PROVISIONING_API_BASE as BASE } from '@grafana/test-utils/handlers';
import server from '@grafana/test-utils/server';
import { type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';
import { ManagerKind } from 'app/features/apiserver/types';
import { fullyLoadedViewItemCollection } from 'app/features/browse-dashboards/fixtures/state.fixtures';
import { type DashboardsTreeItem } from 'app/features/browse-dashboards/types';
import { setupProvisioningMswServer } from 'app/features/provisioning/mocks/server';
import { STARRED_FOLDERS_UID } from 'app/features/search/constants';
import { type DashboardViewItem } from 'app/features/search/types';

import { NestedFolderList, type NestedFolderListProps } from './NestedFolderList';
import { getChildSectionPath } from './utils';

setupProvisioningMswServer();

// A read-only `folder`-target repository: no write workflows.
const READ_ONLY_REPOSITORY: RepositoryView = {
  name: 'repo-1',
  title: 'My Repo',
  type: 'github',
  url: 'https://github.com/grafana/repo',
  branch: 'main',
  target: 'folder',
  workflows: [],
};

// Root folder of the repository above: its uid is the repository name.
const PROVISIONED_FOLDER: DashboardsTreeItem<DashboardViewItem> = {
  item: {
    kind: 'folder',
    uid: 'repo-1',
    title: 'Repo root',
    managedBy: ManagerKind.Repo,
    managerId: 'repo-1',
  },
  level: 0,
  isOpen: false,
};

const NESTED_PROVISIONED_FOLDER: DashboardsTreeItem<DashboardViewItem> = {
  item: {
    ...PROVISIONED_FOLDER.item,
    uid: 'nested-folder',
    title: 'Nested folder',
    parentUID: PROVISIONED_FOLDER.item.uid,
  },
  level: 1,
  isOpen: false,
  parentUID: PROVISIONED_FOLDER.item.uid,
};

function renderList(props: Partial<NestedFolderListProps> = {}, options?: Parameters<typeof render>[1]) {
  return render(
    <NestedFolderList
      items={[PROVISIONED_FOLDER]}
      focusedItemIndex={-1}
      foldersAreOpenable={false}
      idPrefix="test"
      selectedFolder={undefined}
      onFolderExpand={jest.fn()}
      onFolderSelect={jest.fn()}
      isItemLoaded={() => true}
      requestLoadMore={jest.fn()}
      emptyFolders={new Set()}
      {...props}
    />,
    options
  );
}

describe('NestedFolderList', () => {
  let originalProvisioning: boolean;

  beforeEach(() => {
    originalProvisioning = config.provisioningEnabled;
    config.provisioningEnabled = true;
    server.use(http.get(`${BASE}/settings`, () => HttpResponse.json({ items: [READ_ONLY_REPOSITORY] })));
  });

  afterEach(() => {
    config.provisioningEnabled = originalProvisioning;
  });

  it('shows the read-only badge on a provisioned folder row when the user can edit', async () => {
    renderList({ canEdit: true });

    expect(await screen.findByTestId('icon-exchange-alt-lock')).toBeInTheDocument();
  });

  it('keeps the managed badge but hides the lock when the user cannot edit', async () => {
    renderList({ canEdit: false });

    expect(await screen.findByTestId('icon-exchange-alt')).toBeInTheDocument();
    expect(screen.queryByTestId('icon-exchange-alt-lock')).not.toBeInTheDocument();
  });

  it('shows the managed badge for a nested search result', async () => {
    renderList({ items: [NESTED_PROVISIONED_FOLDER], foldersAreOpenable: false });

    expect(await screen.findByTestId('icon-exchange-alt')).toBeInTheDocument();
  });

  it('hides the managed badge for a nested browse row', () => {
    renderList({ items: [NESTED_PROVISIONED_FOLDER], foldersAreOpenable: true });

    expect(screen.queryByTestId('icon-exchange-alt')).not.toBeInTheDocument();
  });

  it('shows the plain badge on a plugin folder whose plugin does not allow edits', () => {
    const item = { kind: 'folder' as const, uid: 'app-root', title: 'App root', managedBy: ManagerKind.Plugin };
    renderList({
      items: [{ ...PROVISIONED_FOLDER, item: { ...item, managerId: 'my-app', managerAllowsEdits: false } }],
      canEdit: true,
    });

    expect(screen.getByTestId('icon-exchange-alt')).toBeInTheDocument();
    expect(screen.queryByTestId('icon-exchange-alt-lock')).not.toBeInTheDocument();
  });

  it('points each open row at the subfolders listed under it, not at what the browse page has loaded', () => {
    const parent: DashboardViewItem = { kind: 'folder', uid: 'parent', title: 'Parent' };
    const child: DashboardViewItem = { kind: 'folder', uid: 'child', title: 'Child', parentUID: parent.uid };
    const dashboard: DashboardViewItem = { kind: 'dashboard', uid: 'dash', title: 'Dash', parentUID: parent.uid };
    const starredParentRow: DashboardsTreeItem = {
      item: parent,
      level: 1,
      isOpen: true,
      parentUID: STARRED_FOLDERS_UID,
      sectionPath: STARRED_FOLDERS_UID,
    };
    renderList(
      {
        items: [
          starredParentRow,
          { item: child, level: 2, isOpen: false, sectionPath: getChildSectionPath(starredParentRow) },
          { item: parent, level: 0, isOpen: true },
          { item: child, level: 1, isOpen: false },
        ],
        foldersAreOpenable: true,
      },
      {
        preloadedState: {
          browseDashboards: {
            rootItems: undefined,
            childrenByParentUID: { [parent.uid]: fullyLoadedViewItemCollection([child, dashboard]) },
            openFolders: {},
            selectedItems: { $all: false, dashboard: {}, folder: {}, panel: {} },
          },
        },
      }
    );

    const [starredParent, starredChild, treeParent, treeChild] = screen.getAllByRole('treeitem');
    expect(starredParent).toHaveAttribute('aria-owns', starredChild.id);
    expect(treeParent).toHaveAttribute('aria-owns', treeChild.id);
  });

  describe('nested plugin-managed browse row', () => {
    const pluginFolder: DashboardsTreeItem<DashboardViewItem> = {
      ...NESTED_PROVISIONED_FOLDER,
      item: { ...NESTED_PROVISIONED_FOLDER.item, managedBy: ManagerKind.Plugin, managerId: 'my-app' },
    };

    it.each([
      { name: 'no manager', parentManager: {} },
      { name: 'another plugin', parentManager: { managedBy: ManagerKind.Plugin, managerId: 'other-app' } },
    ])('shows the badge when its parent has $name', ({ parentManager }) => {
      renderList({ items: [{ ...pluginFolder, parentManager }], foldersAreOpenable: true });

      expect(screen.getByTestId(/^icon-exchange-alt/)).toBeInTheDocument();
    });

    it('hides the badge when its parent is managed by the same plugin', () => {
      renderList({ items: [{ ...pluginFolder, parentManager: pluginFolder.item }], foldersAreOpenable: true });

      expect(screen.queryByTestId(/^icon-exchange-alt/)).not.toBeInTheDocument();
    });
  });
});
