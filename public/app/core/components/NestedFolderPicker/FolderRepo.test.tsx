import { HttpResponse, delay, http } from 'msw';
import { render, screen, waitFor } from 'test/test-utils';

import { config } from '@grafana/runtime';
import { FOLDER_BY_NAME_URL, PROVISIONING_API_BASE as BASE } from '@grafana/test-utils/handlers';
import server from '@grafana/test-utils/server';
import { type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';
import { contextSrv } from 'app/core/services/context_srv';
import { ManagerKind } from 'app/features/apiserver/types';
import { setupProvisioningMswServer } from 'app/features/provisioning/mocks/server';
import { type DashboardViewItem } from 'app/features/search/types';

import { FolderRepo } from './FolderRepo';

setupProvisioningMswServer();

const REPOSITORY: RepositoryView = {
  name: 'repo-1',
  title: 'My Repo',
  type: 'github',
  url: 'https://github.com/grafana/repo',
  branch: 'main',
  target: 'folder',
  workflows: ['write'],
};

// Root folder of a `folder`-target repository: its uid is the repository name.
const ROOT_FOLDER: DashboardViewItem = {
  kind: 'folder',
  uid: 'repo-1',
  title: 'Repo root',
  managedBy: ManagerKind.Repo,
  managerId: 'repo-1',
};

/** Override the frontend settings endpoint that `useGetResourceRepositoryView` reads from. */
function mockRepositories(repositories: RepositoryView[]) {
  server.use(http.get(`${BASE}/settings`, () => HttpResponse.json({ items: repositories })));
}

describe('FolderRepo', () => {
  let originalProvisioning: boolean;
  let originalIsEditor: boolean;

  beforeEach(() => {
    originalProvisioning = config.provisioningEnabled;
    originalIsEditor = contextSrv.isEditor;
    config.provisioningEnabled = true;
  });

  afterEach(() => {
    config.provisioningEnabled = originalProvisioning;
    contextSrv.isEditor = originalIsEditor;
  });

  it.each([
    { name: 'no folder', folder: undefined },
    { name: 'an unmanaged folder', folder: { ...ROOT_FOLDER, managedBy: undefined, managerId: undefined } },
  ])('renders nothing for $name', ({ folder }) => {
    render(<FolderRepo folder={folder} canEdit />);

    expect(screen.queryByTestId('icon-exchange-alt')).not.toBeInTheDocument();
  });

  describe('plugin-managed folder', () => {
    const PLUGIN_FOLDER: DashboardViewItem = {
      kind: 'folder',
      uid: 'app-root',
      title: 'App root',
      managedBy: ManagerKind.Plugin,
      managerId: 'my-app',
    };

    it('renders the read-only badge, without a repository lookup, when the plugin does not allow edits', async () => {
      let settingsRequests = 0;
      server.use(
        http.get(`${BASE}/settings`, () => {
          settingsRequests += 1;
          return HttpResponse.json({ items: [] });
        })
      );

      const { user } = render(<FolderRepo folder={{ ...PLUGIN_FOLDER, managerAllowsEdits: false }} canEdit />);
      await user.hover(screen.getByTestId('icon-exchange-alt-lock'));

      expect(await screen.findByText('Read only, Managed by: Plugin my-app')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Managed resource actions' })).not.toBeInTheDocument();
      expect(settingsRequests).toBe(0);
    });

    it.each([
      { name: 'the plugin allows edits', folder: { ...PLUGIN_FOLDER, managerAllowsEdits: true }, canEdit: true },
      { name: 'the value is unknown, as on search hits', folder: PLUGIN_FOLDER, canEdit: true },
      {
        name: 'the user cannot edit the folder',
        folder: { ...PLUGIN_FOLDER, managerAllowsEdits: false },
        canEdit: false,
      },
    ])('renders the plain badge when $name', async ({ folder, canEdit }) => {
      const { user } = render(<FolderRepo folder={folder} canEdit={canEdit} />);
      await user.hover(screen.getByTestId('icon-exchange-alt'));

      expect(await screen.findByText('Managed by: Plugin my-app')).toBeInTheDocument();
      expect(screen.queryByTestId('icon-exchange-alt-lock')).not.toBeInTheDocument();
    });

    it.each([
      { name: 'an unmanaged parent', parent: {} },
      { name: 'a parent of another plugin', parent: { managedBy: ManagerKind.Plugin, managerId: 'other-app' } },
    ])('renders the badge below $name', ({ parent }) => {
      render(<FolderRepo folder={PLUGIN_FOLDER} parent={parent} canEdit />);

      expect(screen.getByTestId('icon-exchange-alt')).toBeInTheDocument();
    });

    it.each([
      { name: 'below a folder of the same plugin', folder: PLUGIN_FOLDER, parent: PLUGIN_FOLDER },
      {
        name: 'for a plugin-managed dashboard',
        folder: { ...PLUGIN_FOLDER, kind: 'dashboard' as const },
        parent: undefined,
      },
      ...[ManagerKind.Terraform, ManagerKind.Kubectl, ManagerKind.FileProvisioning].map((managedBy) => ({
        name: `for a folder managed by ${managedBy}`,
        folder: { ...PLUGIN_FOLDER, managedBy },
        parent: undefined,
      })),
    ])('renders nothing $name', ({ folder, parent }) => {
      render(<FolderRepo folder={folder} parent={parent} canEdit />);

      expect(screen.queryByTestId(/^icon-exchange-alt/)).not.toBeInTheDocument();
    });
  });

  it('renders the resolved repository badge for a managed folder', async () => {
    mockRepositories([REPOSITORY]);

    const { user } = render(<FolderRepo folder={ROOT_FOLDER} />);
    await user.hover(await screen.findByTestId('icon-exchange-alt'));

    expect(await screen.findByText('Managed by: Repository My Repo')).toBeInTheDocument();
  });

  it.each([
    { name: 'an item with a manager id', folder: ROOT_FOLDER },
    { name: 'a legacy item without a manager id', folder: { ...ROOT_FOLDER, managerId: undefined } },
  ])('hides the badge on an instance-managed setup for $name', async ({ folder }) => {
    mockRepositories([{ ...REPOSITORY, target: 'instance' }]);

    render(<FolderRepo folder={folder} canEdit />);

    await waitFor(() => expect(screen.queryByTestId('icon-exchange-alt')).not.toBeInTheDocument());
  });

  it('resolves the repository from the manager id without requesting the folder', async () => {
    let folderRequests = 0;
    server.use(
      http.get(FOLDER_BY_NAME_URL, () => {
        folderRequests += 1;
        return HttpResponse.json({}, { status: 404 });
      })
    );
    mockRepositories([REPOSITORY]);
    // Top-level folder of a folderless repository: its uid is not the repository name, so only
    // the manager id can identify the repository.
    const folder: DashboardViewItem = { ...ROOT_FOLDER, uid: 'abc123' };

    const { user } = render(<FolderRepo folder={folder} canEdit />);
    await user.hover(screen.getByTestId('icon-exchange-alt'));

    expect(await screen.findByText('Managed by: Repository My Repo')).toBeInTheDocument();
    expect(folderRequests).toBe(0);
  });

  it('falls back to the repository name in the tooltip when it has no title', async () => {
    mockRepositories([{ ...REPOSITORY, title: '' }]);

    const { user } = render(<FolderRepo folder={ROOT_FOLDER} canEdit />);
    await user.hover(screen.getByTestId('icon-exchange-alt'));

    expect(await screen.findByText('Managed by: Repository repo-1')).toBeInTheDocument();
  });

  it('renders the generic repository badge for a legacy item without a manager id', async () => {
    mockRepositories([REPOSITORY]);

    const { user } = render(<FolderRepo folder={{ ...ROOT_FOLDER, managerId: undefined }} />);
    await user.hover(screen.getByTestId('icon-exchange-alt'));

    expect(await screen.findByText('Managed by: Repository')).toBeInTheDocument();
  });

  it('renders the read-only badge when the repository has no workflows', async () => {
    mockRepositories([{ ...REPOSITORY, workflows: [] }]);

    const { user } = render(<FolderRepo folder={ROOT_FOLDER} canEdit />);
    await user.hover(await screen.findByTestId('icon-exchange-alt-lock'));

    expect(await screen.findByText('Read only, Managed by: Repository My Repo')).toBeInTheDocument();
  });

  it('keeps the managed badge but drops the lock when the user cannot edit the folder', async () => {
    mockRepositories([{ ...REPOSITORY, workflows: [] }]);

    const { user } = render(<FolderRepo folder={ROOT_FOLDER} canEdit={false} />);
    await user.hover(screen.getByTestId('icon-exchange-alt'));

    expect(await screen.findByText('Managed by: Repository My Repo')).toBeInTheDocument();
    expect(screen.queryByTestId('icon-exchange-alt-lock')).not.toBeInTheDocument();
  });

  it('renders the orphaned badge when the manager id names a deleted repository', async () => {
    mockRepositories([{ ...REPOSITORY, name: 'other-repo' }]);

    const { user } = render(<FolderRepo folder={ROOT_FOLDER} canEdit />);

    const orphanedBadge = await screen.findByTestId('icon-exclamation-triangle');
    expect(screen.queryByTestId('icon-exchange-alt')).not.toBeInTheDocument();
    await user.hover(orphanedBadge);
    expect(await screen.findByText('Repository not found')).toBeInTheDocument();
  });

  it('keeps the plain badge instead of the orphaned one while the repository lookup is pending', () => {
    server.use(
      http.get(`${BASE}/settings`, async () => {
        await delay('infinite');
        return HttpResponse.json({ items: [] });
      })
    );

    render(<FolderRepo folder={ROOT_FOLDER} canEdit />);

    expect(screen.getByTestId('icon-exchange-alt')).toBeInTheDocument();
    expect(screen.queryByTestId('icon-exclamation-triangle')).not.toBeInTheDocument();
  });

  it('shows the resolved badge without repository actions when the picker omits the link', async () => {
    contextSrv.isEditor = true;
    mockRepositories([REPOSITORY]);

    const { user } = render(<FolderRepo folder={ROOT_FOLDER} sourcePath="dashboards" canEdit />);
    await user.hover(await screen.findByTestId('icon-exchange-alt'));

    expect(await screen.findByText('Managed by: Repository My Repo')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Managed resource actions' })).not.toBeInTheDocument();
  });

  it('links to the folder in the repository tree when repository actions are enabled', async () => {
    contextSrv.isEditor = true;
    mockRepositories([REPOSITORY]);

    const { user } = render(<FolderRepo folder={ROOT_FOLDER} enableRepositoryLink sourcePath="dashboards" canEdit />);
    await user.click(await screen.findByRole('button', { name: 'Managed resource actions' }));

    expect(await screen.findByRole('menuitem', { name: /view source/i })).toHaveAttribute(
      'href',
      'https://github.com/grafana/repo/tree/main/dashboards'
    );
  });
});
