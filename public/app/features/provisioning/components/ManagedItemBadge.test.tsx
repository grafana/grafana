import { HttpResponse, http } from 'msw';
import { render, screen } from 'test/test-utils';

import { config } from '@grafana/runtime';
import { PROVISIONING_API_BASE as BASE } from '@grafana/test-utils/handlers';
import server from '@grafana/test-utils/server';
import { ManagerKind } from 'app/features/apiserver/types';
import { setupProvisioningMswServer } from 'app/features/provisioning/mocks/server';
import { type DashboardViewItem } from 'app/features/search/types';

import { ManagedItemBadge } from './ManagedItemBadge';

setupProvisioningMswServer();

const PLUGIN_FOLDER: DashboardViewItem = {
  kind: 'folder',
  uid: 'app-root',
  title: 'App root',
  managedBy: ManagerKind.Plugin,
  managerId: 'my-app',
};

/** Counts the repository settings requests a badge makes. */
function countSettingsRequests() {
  const counter = { requests: 0 };
  server.use(
    http.get(`${BASE}/settings`, () => {
      counter.requests += 1;
      return HttpResponse.json({
        items: [
          {
            name: 'repo-1',
            title: 'My Repo',
            type: 'github',
            url: 'https://github.com/grafana/repo',
            branch: 'main',
            target: 'folder',
            workflows: ['write'],
          },
        ],
      });
    })
  );
  return counter;
}

describe('ManagedItemBadge', () => {
  let originalProvisioning: boolean;

  beforeEach(() => {
    originalProvisioning = config.provisioningEnabled;
    config.provisioningEnabled = true;
  });

  afterEach(() => {
    config.provisioningEnabled = originalProvisioning;
  });

  it.each([
    { name: 'no item', item: undefined },
    { name: 'an unmanaged item', item: { ...PLUGIN_FOLDER, managedBy: undefined, managerId: undefined } },
    { name: 'a plugin-managed dashboard', item: { ...PLUGIN_FOLDER, kind: 'dashboard' as const } },
    ...[ManagerKind.Terraform, ManagerKind.Kubectl, ManagerKind.FileProvisioning, ManagerKind.ClassicFP].map(
      (managedBy) => ({ name: `a folder managed by ${managedBy}`, item: { ...PLUGIN_FOLDER, managedBy } })
    ),
  ])('renders nothing for $name', ({ item }) => {
    render(<ManagedItemBadge item={item} canEdit />);

    expect(screen.queryByTestId('icon-exchange-alt')).not.toBeInTheDocument();
    expect(screen.queryByTestId('icon-exchange-alt-lock')).not.toBeInTheDocument();
  });

  it('renders the read-only badge for a plugin-managed folder, without a repository lookup', async () => {
    const settings = countSettingsRequests();

    const { user } = render(<ManagedItemBadge item={PLUGIN_FOLDER} canEdit />);
    await user.hover(screen.getByTestId('icon-exchange-alt-lock'));

    expect(await screen.findByText('Read only, managed by: Plugin my-app')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Managed resource actions' })).not.toBeInTheDocument();
    expect(settings.requests).toBe(0);
  });

  it.each([
    { name: 'the plugin allows edits', item: { ...PLUGIN_FOLDER, managerAllowsEdits: true }, canEdit: true },
    { name: 'the user cannot edit the folder', item: PLUGIN_FOLDER, canEdit: false },
  ])('renders the managed badge without the lock when $name', async ({ item, canEdit }) => {
    const { user } = render(<ManagedItemBadge item={item} canEdit={canEdit} />);
    await user.hover(screen.getByTestId('icon-exchange-alt'));

    expect(await screen.findByText('Managed by: Plugin my-app')).toBeInTheDocument();
    expect(screen.queryByTestId('icon-exchange-alt-lock')).not.toBeInTheDocument();
  });

  it('renders a plugin-managed folder DTO, which has no kind, as a folder', async () => {
    const { user } = render(<ManagedItemBadge item={{ managedBy: ManagerKind.Plugin, managerId: 'my-app' }} canEdit />);
    await user.hover(screen.getByTestId('icon-exchange-alt-lock'));

    expect(await screen.findByText('Read only, managed by: Plugin my-app')).toBeInTheDocument();
  });

  it('resolves the repository of a repository-managed item', async () => {
    const settings = countSettingsRequests();

    const { user } = render(
      <ManagedItemBadge item={{ ...PLUGIN_FOLDER, managedBy: ManagerKind.Repo, managerId: 'repo-1' }} />
    );
    await user.hover(await screen.findByTestId('icon-exchange-alt'));

    expect(await screen.findByText('Managed by: Repository My Repo')).toBeInTheDocument();
    expect(settings.requests).toBeGreaterThan(0);
  });
});
