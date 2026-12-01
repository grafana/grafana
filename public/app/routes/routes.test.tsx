import { type ComponentType, Suspense } from 'react';
import { render, screen } from 'test/test-utils';

import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { CORE_KINDS } from 'app/core/kinds/coreKinds';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { getAppRoutes } from './routes';

// getAppPluginRoutes reads the Redux store, which isn't set up in this unit test.
jest.mock('app/features/plugins/routes', () => ({
  getAppPluginRoutes: () => [],
}));

// The menu entries the backend sent; routes whose access the browser can't check require theirs.
const mockNavIndex: Record<string, { id: string; text: string }> = {};
jest.mock('app/store/store', () => ({
  ...jest.requireActual('app/store/store'),
  getState: () => ({ navIndex: mockNavIndex }),
}));

jest.mock('../features/notebook/pages/NotebookRenderPage', () => ({
  __esModule: true,
  default: () => <div data-testid="notebook-render-page" />,
}));

describe('admin route guards', () => {
  const previousPermissions = contextSrv.user.permissions;

  beforeEach(() => {
    mockNavIndex['global-orgs'] = { id: 'global-orgs', text: 'Organizations' };
    mockNavIndex.upgrading = { id: 'upgrading', text: 'Stats and license' };
  });

  afterEach(() => {
    contextSrv.user.permissions = previousPermissions;
    for (const id of Object.keys(mockNavIndex)) {
      delete mockNavIndex[id];
    }
  });

  function getRouteRolesGuard(path: string) {
    const route = getAppRoutes().find((r) => r.path === path);
    if (!route?.roles) {
      throw new Error(`Route not found or has no roles guard: ${path}`);
    }
    return route.roles;
  }

  // Each permission-gated /admin route mirrors the backend `authorize(...)` check in pkg/api/api.go.
  const permissionGatedRoutes: Array<[string, AccessControlAction]> = [
    ['/admin/settings', AccessControlAction.SettingsRead],
    ['/admin/users', AccessControlAction.UsersRead],
    ['/admin/users/create', AccessControlAction.UsersCreate],
    ['/admin/users/edit/:id', AccessControlAction.UsersRead],
    ['/admin/orgs', AccessControlAction.OrgsRead],
    ['/admin/orgs/edit/:id', AccessControlAction.OrgsRead],
    ['/admin/stats', AccessControlAction.ActionServerStatsRead],
    ['/admin/authentication/ldap', AccessControlAction.LDAPStatusRead],
  ];

  it.each(permissionGatedRoutes)('rejects %s without the required permission', (path) => {
    contextSrv.user.permissions = {};

    expect(getRouteRolesGuard(path)()).toEqual(['Reject']);
  });

  it.each(permissionGatedRoutes)('allows %s with the required permission', (path, action) => {
    contextSrv.user.permissions = { [action]: true };

    expect(getRouteRolesGuard(path)()).toEqual([]);
  });

  it.each(['/admin/orgs', '/admin/orgs/edit/:id'])(
    'rejects %s when the backend left out the Organizations menu entry',
    (path) => {
      contextSrv.user.permissions = { [AccessControlAction.OrgsRead]: true };
      delete mockNavIndex['global-orgs'];

      expect(getRouteRolesGuard(path)()).toEqual(['Reject']);
    }
  );

  it('allows /admin/upgrading only with its menu entry', () => {
    expect(getRouteRolesGuard('/admin/upgrading')()).toEqual([]);

    delete mockNavIndex.upgrading;

    expect(getRouteRolesGuard('/admin/upgrading')()).toEqual(['Reject']);
  });

  it('allows /admin/users with org users read permission only', () => {
    contextSrv.user.permissions = { [AccessControlAction.OrgUsersRead]: true };

    expect(getRouteRolesGuard('/admin/users')()).toEqual([]);
  });
});

describe('notebooks route guards', () => {
  const previousPermissions = contextSrv.user.permissions;

  afterEach(() => {
    contextSrv.user.permissions = previousPermissions;
  });

  function getRouteRolesGuard(path: string) {
    const route = getAppRoutes().find((r) => r.path === path);
    if (!route?.roles) {
      throw new Error(`Route not found or has no roles guard: ${path}`);
    }
    return route.roles;
  }

  const notebookRoutes = ['/notebooks', '/notebooks/:uid/:slug?', '/notebooks/:uid/render'];

  it.each(notebookRoutes)('rejects %s without notebooks:read', (path) => {
    contextSrv.user.permissions = {};

    expect(getRouteRolesGuard(path)()).toEqual(['Reject']);
  });

  it.each(notebookRoutes)('allows %s with notebooks:read', (path) => {
    contextSrv.user.permissions = { [AccessControlAction.NotebooksRead]: true };

    expect(getRouteRolesGuard(path)()).toEqual([]);
  });

  // The blank route is the only notebook one that writes, so reading is not enough to reach it.
  it('rejects /notebooks/new without notebooks:create', () => {
    contextSrv.user.permissions = { [AccessControlAction.NotebooksRead]: true };

    expect(getRouteRolesGuard('/notebooks/new')()).toEqual(['Reject']);
  });

  // The route creates a notebook, which the apiserver authorizes with its own action — write alone
  // would admit a user whose save is then denied.
  it('allows /notebooks/new with notebooks:create', () => {
    contextSrv.user.permissions = { [AccessControlAction.NotebooksCreate]: true };

    expect(getRouteRolesGuard('/notebooks/new')()).toEqual([]);
  });

  it('rejects /notebooks/new for a writer who cannot create', () => {
    contextSrv.user.permissions = { [AccessControlAction.NotebooksWrite]: true };

    expect(getRouteRolesGuard('/notebooks/new')()).toEqual(['Reject']);
  });

  it('renders the notebook render route without app chrome, on its own page', () => {
    const routes = getAppRoutes();
    const renderRoute = routes.find((r) => r.path === '/notebooks/:uid/render');
    const viewRoute = routes.find((r) => r.path === '/notebooks/:uid/:slug?');

    expect(renderRoute?.chromeless).toBe(true);
    expect(renderRoute?.component).toBeDefined();
    expect(renderRoute?.component).not.toBe(viewRoute?.component);
    expect(viewRoute?.chromeless).toBeFalsy();
  });

  it('resolves the render route to the notebook render page', async () => {
    const route = getAppRoutes().find((r) => r.path === '/notebooks/:uid/render');
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the stub above reads no route props
    const RenderPage = route?.component as unknown as ComponentType;

    render(
      <Suspense fallback={null}>
        <RenderPage />
      </Suspense>
    );

    expect(await screen.findByTestId('notebook-render-page')).toBeInTheDocument();
  });

  /**
   * A notebook created by typing moves from /notebooks/new to /notebooks/<uid> while somebody is
   * mid-sentence. Two SafeDynamicImport calls would give the two routes two component identities, so
   * React would unmount one and mount the other, and every cell's editor was rebuilt underneath the
   * writer. One shared component makes that a parameter change instead.
   */
  it('renders both notebook page routes through one component, so moving between them is not a remount', () => {
    const routes = getAppRoutes();
    const blank = routes.find((r) => r.path === '/notebooks/new');
    const byUid = routes.find((r) => r.path === '/notebooks/:uid/:slug?');

    expect(blank?.component).toBeDefined();
    expect(blank?.component).toBe(byUid?.component);
  });
});

describe('variables route guards', () => {
  const previousPermissions = contextSrv.user.permissions;

  afterEach(() => {
    contextSrv.user.permissions = previousPermissions;
  });

  function getRouteRolesGuard(path: string) {
    const route = getAppRoutes().find((r) => r.path === path);
    if (!route?.roles) {
      throw new Error(`Route not found or has no roles guard: ${path}`);
    }
    return route.roles;
  }

  const permissionGatedRoutes: Array<[string, AccessControlAction]> = [
    ['/dashboards/variables', AccessControlAction.VariablesRead],
    ['/dashboards/variables/new', AccessControlAction.VariablesCreate],
  ];

  it.each(permissionGatedRoutes)('rejects %s without the required permission', (path) => {
    contextSrv.user.permissions = {};

    expect(getRouteRolesGuard(path)()).toEqual(['Reject']);
  });

  it.each(permissionGatedRoutes)('allows %s with the required permission', (path, action) => {
    contextSrv.user.permissions = { [action]: true };

    expect(getRouteRolesGuard(path)()).toEqual([]);
  });

  // Route guards look at flattened user.permissions, not orgRole. Viewers always have
  // variables:read (fixed:variables:reader); folder Edit also grants variables:create/write.
  it('allows a Viewer (variables:read only) to open the list but not create or edit', () => {
    contextSrv.user.permissions = { [AccessControlAction.VariablesRead]: true };

    expect(getRouteRolesGuard('/dashboards/variables')()).toEqual([]);
    expect(getRouteRolesGuard('/dashboards/variables/new')()).toEqual(['Reject']);
    expect(getRouteRolesGuard('/dashboards/variables/edit/:name')()).toEqual(['Reject']);
  });

  it('allows a Viewer with folder Edit to open list, create, and edit', () => {
    contextSrv.user.permissions = {
      [AccessControlAction.VariablesRead]: true,
      [AccessControlAction.VariablesCreate]: true,
      [AccessControlAction.VariablesWrite]: true,
    };

    expect(getRouteRolesGuard('/dashboards/variables')()).toEqual([]);
    expect(getRouteRolesGuard('/dashboards/variables/new')()).toEqual([]);
    expect(getRouteRolesGuard('/dashboards/variables/edit/:name')()).toEqual([]);
  });

  it.each([AccessControlAction.VariablesWrite, AccessControlAction.VariablesCreate])(
    'allows /dashboards/variables/edit/:name with %s',
    (action) => {
      contextSrv.user.permissions = { [action]: true };

      expect(getRouteRolesGuard('/dashboards/variables/edit/:name')()).toEqual([]);
    }
  );
});

// Plugins build the link to a kind's create page from the path alone, so a page that moves breaks the
// link without failing any build. The connection and datasource pages are left out: the first needs
// provisioning on, and the second sits under the connections page's own routes.
describe('create routes of the core kinds', () => {
  let hasPermission: jest.SpyInstance;

  // A user who can create every kind, so each kind gives its path
  beforeEach(() => {
    setTestFlags({ [FlagKeys.DashboardNotebooks]: true, [FlagKeys.PlaylistsRBAC]: true });
    hasPermission = jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  });

  afterEach(() => {
    setTestFlags({});
    hasPermission.mockRestore();
  });

  it.each(['dashboard', 'notebook', 'playlist'] as const)(
    'registers a route for the page that creates a %s',
    (kind) => {
      const path = CORE_KINDS[kind].getCreateRoute();

      expect(path).toBeDefined();
      // Routes match the path alone, and a create route may carry a query, such as the mode a new notebook opens in
      expect(getAppRoutes().find((route) => route.path === path?.split('?')[0])).toBeDefined();
    }
  );
});
