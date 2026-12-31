import { act, renderHook } from '@testing-library/react';

import { config } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { type KindInfo } from '@grafana/runtime/unstable';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv } from 'app/core/services/context_srv';
import { notebookCreatePermission } from 'app/features/notebook/permissions';
import { AccessControlAction } from 'app/types/accessControl';

import {
  addKinds,
  addManifestKinds,
  CORE_KINDS,
  coversGroup,
  findKind,
  findKindByResource,
  getAppKinds,
  getKinds,
  isSameKind,
  subscribeToAppKinds,
  useKinds,
} from './coreKinds';

describe('getRoute', () => {
  it('encodes the object name', () => {
    expect(CORE_KINDS.folder.getRoute('a b/c')).toBe('/dashboards/f/a%20b%2Fc');
  });

  it('leaves the path after the name as written', () => {
    expect(CORE_KINDS.connection.getRoute('a b/c')).toBe('/admin/provisioning/connections/a%20b%2Fc/edit');
  });
});

describe('getCreateRoute', () => {
  const { permissions } = contextSrv.user;
  const { isEditor } = contextSrv;
  const { provisioningEnabled } = config;

  beforeEach(() => {
    setTestFlags({ [FlagKeys.DashboardNotebooks]: true, [FlagKeys.PlaylistsRBAC]: true });
    config.provisioningEnabled = true;
    notebookCreatePermission.inGeneral = true;
    contextSrv.user.permissions = {};
  });

  afterEach(() => {
    setTestFlags({});
    config.provisioningEnabled = provisioningEnabled;
    notebookCreatePermission.inGeneral = false;
    contextSrv.user.permissions = permissions;
    contextSrv.isEditor = isEditor;
  });

  it.each([
    ['dashboard', AccessControlAction.DashboardsCreate],
    ['notebook', AccessControlAction.NotebooksCreate],
    ['playlist', AccessControlAction.PlaylistsWrite],
    ['connection', AccessControlAction.ProvisioningConnectionsCreate],
    ['datasource', AccessControlAction.DataSourcesCreate],
  ] as const)('gives the page that creates a %s to a user with %s, and none without it', (kind, action) => {
    expect(CORE_KINDS[kind].getCreateRoute()).toBeUndefined();

    contextSrv.user.permissions = { [action]: true };
    expect(CORE_KINDS[kind].getCreateRoute()).toBeDefined();
  });

  it('names the folder to create a dashboard in, encoded', () => {
    contextSrv.user.permissions = { [AccessControlAction.DashboardsCreate]: true };

    expect(CORE_KINDS.dashboard.getCreateRoute({ folderUid: 'a b/c' })).toBe('/dashboard/new?folderUid=a%20b%2Fc');
  });

  it('answers for the folder whose access the caller passes, whatever the user may do elsewhere', () => {
    contextSrv.user.permissions = { [AccessControlAction.DashboardsCreate]: true };
    const refuses = { accessControl: {} };
    const allows = { accessControl: { [AccessControlAction.DashboardsCreate]: true } };

    expect(CORE_KINDS.dashboard.getCreateRoute({ folderUid: 'f1', folderAccess: refuses })).toBeUndefined();
    expect(CORE_KINDS.dashboard.getCreateRoute({ folderUid: 'f1', folderAccess: allows })).toBe(
      '/dashboard/new?folderUid=f1'
    );
  });

  // Storage keeps every notebook out of folders, so the folder a caller is in says nothing about one
  it('gives the notebook page whatever the folder, since a notebook is created outside it', () => {
    contextSrv.user.permissions = { [AccessControlAction.NotebooksCreate]: true };

    expect(CORE_KINDS.notebook.getCreateRoute({ folderUid: 'f1', folderAccess: { accessControl: {} } })).toBe(
      '/notebooks/new?edit=true'
    );
  });

  it('gives no notebook page while notebooks are off, even to a user with the permission', () => {
    setTestFlags({ [FlagKeys.DashboardNotebooks]: false });
    contextSrv.user.permissions = { [AccessControlAction.NotebooksCreate]: true };

    expect(CORE_KINDS.notebook.getCreateRoute()).toBeUndefined();
  });

  it('gives no connection page while provisioning is off, even to a user with the permission', () => {
    config.provisioningEnabled = false;
    contextSrv.user.permissions = { [AccessControlAction.ProvisioningConnectionsCreate]: true };

    expect(CORE_KINDS.connection.getCreateRoute()).toBeUndefined();
  });

  it('gives an editor the playlist page while playlists have no permissions of their own', () => {
    setTestFlags({ [FlagKeys.PlaylistsRBAC]: false });
    contextSrv.isEditor = true;

    expect(CORE_KINDS.playlist.getCreateRoute()).toBeDefined();
  });
});

describe('labels', () => {
  it('start with a capital by default and read mid-sentence on request', () => {
    expect(CORE_KINDS.librarypanel.getLabel()).toBe('Library panel');
    expect(CORE_KINDS.librarypanel.getLabel({ upperFirst: false })).toBe('library panel');
    expect(CORE_KINDS.datasource.getPluralLabel()).toBe('Data sources');
  });
});

// Data sources are the one kind whose `group` is a storage collection rather than a served group:
// each plugin serves its own `{plugin}.datasource.grafana.app`, and that is the group a single
// resource carries.
describe('collection groups', () => {
  const testdata = 'grafana-testdata-datasource.datasource.grafana.app';

  it('matches a served group inside the collection as well as the collection itself', () => {
    expect(coversGroup(CORE_KINDS.datasource, testdata)).toBe(true);
    expect(coversGroup(CORE_KINDS.datasource, 'datasource.grafana.app')).toBe(true);
  });

  it('does not match a group that merely looks similar', () => {
    expect(coversGroup(CORE_KINDS.datasource, 'notdatasource.grafana.app')).toBe(false);
    expect(coversGroup(CORE_KINDS.datasource, 'datasource.grafana.app.evil')).toBe(false);
  });

  it('leaves a kind served under its own group matching exactly', () => {
    expect(coversGroup(CORE_KINDS.dashboard, 'dashboard.grafana.app')).toBe(true);
    expect(coversGroup(CORE_KINDS.dashboard, 'v2.dashboard.grafana.app')).toBe(false);
  });

  it('resolves an object under a served group back to the kind', () => {
    expect(findKind(testdata, 'DataSource')).toBe(CORE_KINDS.datasource);
  });
});

describe('findKind', () => {
  it('tells apart kinds that share a group', () => {
    expect(findKind('dashboard.grafana.app', 'Dashboard')).toBe(CORE_KINDS.dashboard);
    expect(findKind('dashboard.grafana.app', 'Notebook')).toBe(CORE_KINDS.notebook);
    expect(findKind('dashboard.grafana.app', 'LibraryPanel')).toBe(CORE_KINDS.librarypanel);
  });

  it('finds nothing for a kind the group does not serve', () => {
    expect(findKind('dashboard.grafana.app', 'Playlist')).toBeUndefined();
  });

  it('finds nothing without a group or a kind', () => {
    expect(findKind(undefined, 'DataSource')).toBeUndefined();
    expect(findKind('dashboard.grafana.app', undefined)).toBeUndefined();
  });
});

describe('isSameKind', () => {
  it('matches a copy of a kind by its group and kind', () => {
    expect(isSameKind({ ...CORE_KINDS.dashboard }, CORE_KINDS.dashboard)).toBe(true);
  });

  it('tells apart kinds with the same name in different groups', () => {
    expect(isSameKind({ group: 'dashboardv2.example.app', kind: 'Dashboard' }, CORE_KINDS.dashboard)).toBe(false);
  });
});

describe('findKindByResource', () => {
  it('finds a core kind by its group and plural resource name', () => {
    expect(findKindByResource('playlist.grafana.app', 'playlists')).toBe(CORE_KINDS.playlist);
    expect(findKindByResource('dashboard.grafana.app', 'dashboards')).toBe(CORE_KINDS.dashboard);
  });

  it('finds nothing for a resource the group does not serve', () => {
    expect(findKindByResource('folder.grafana.app', 'dashboards')).toBeUndefined();
  });

  it('finds nothing without a group or a resource', () => {
    expect(findKindByResource(undefined, CORE_KINDS.datasource.resource)).toBeUndefined();
    expect(findKindByResource('dashboard.grafana.app', undefined)).toBeUndefined();
  });

  it('finds a kind served inside a collection group', () => {
    expect(findKindByResource(`prometheus.${CORE_KINDS.datasource.group}`, CORE_KINDS.datasource.resource)).toBe(
      CORE_KINDS.datasource
    );
  });
});

describe('app kinds', () => {
  const group = 'example.ext.grafana.app';

  function appKind(kind: string, label: string): KindInfo {
    return {
      group,
      kind,
      resource: `${kind.toLowerCase()}s`,
      folderScoped: false,
      getLabel: () => label,
      getPluralLabel: () => `${label}s`,
      icon: 'tag-alt',
    };
  }

  it('finds a kind that a plugin adds by its group and kind', () => {
    const note = appKind('Note', 'Note');
    addKinds([note]);

    expect(findKind(group, 'Note')).toBe(note);
    expect(findKind('other.ext.grafana.app', 'Note')).toBeUndefined();
    expect(findKindByResource(group, 'notes')).toBe(note);
    expect(findKindByResource('other.ext.grafana.app', 'notes')).toBeUndefined();
    expect(getKinds()).toEqual(expect.arrayContaining([CORE_KINDS.dashboard, note]));
  });

  it('keeps a kind with a core kind name apart when its group differs', () => {
    const dashboard = { ...appKind('Dashboard', 'Plugin dashboard'), group: 'dashboardv2.example.app' };
    addKinds([dashboard]);

    expect(findKind('dashboardv2.example.app', 'Dashboard')).toBe(dashboard);
    expect(findKindByResource('dashboardv2.example.app', 'dashboards')).toBe(dashboard);
    expect(findKind('dashboard.grafana.app', 'Dashboard')).toBe(CORE_KINDS.dashboard);
    expect(findKindByResource('dashboard.grafana.app', 'dashboards')).toBe(CORE_KINDS.dashboard);
  });

  it('keeps the core row when a plugin adds a kind that Grafana serves', () => {
    addKinds([{ ...appKind('Dashboard', 'Plugin dashboard'), group: 'dashboard.grafana.app' }]);

    expect(findKind('dashboard.grafana.app', 'Dashboard')).toBe(CORE_KINDS.dashboard);
    expect(getAppKinds().some((kind) => kind.group === 'dashboard.grafana.app')).toBe(false);
  });

  it('replaces a kind that a plugin adds again', () => {
    addKinds([appKind('Widget', 'Old widget')]);
    addKinds([appKind('Widget', 'New widget')]);

    expect(getAppKinds().filter((kind) => kind.kind === 'Widget')).toHaveLength(1);
    expect(findKind(group, 'Widget')?.getLabel()).toBe('New widget');
  });

  it('keeps a kind from an app manifest when a plugin adds the same kind, before or after', () => {
    addKinds([appKind('Report', 'Plugin report')]);
    addManifestKinds([appKind('Report', 'Manifest report')]);
    addKinds([appKind('Report', 'Later plugin report')]);

    expect(findKind(group, 'Report')?.getLabel()).toBe('Manifest report');
  });

  it('returns the same list of kinds while no plugin adds one', () => {
    expect(getKinds()).toBe(getKinds());
  });

  it('leaves a list of kinds it returned as it was when a plugin adds one', () => {
    const before = getKinds();
    const sprocket = appKind('Sprocket', 'Sprocket');
    addKinds([sprocket]);

    expect(getKinds()).toContain(sprocket);
    expect(before).not.toContain(sprocket);
  });

  it('looks a kind up in the list it is given instead of the registry', () => {
    const lever = appKind('Lever', 'Lever');

    expect(findKind(group, 'Lever', [lever])).toBe(lever);
    expect(findKindByResource(group, 'levers', [lever])).toBe(lever);
    expect(findKind('dashboard.grafana.app', 'Dashboard', [lever])).toBeUndefined();
    expect(findKindByResource('dashboard.grafana.app', 'dashboards', [lever])).toBeUndefined();
  });

  it('tells a listener each time a plugin adds a kind, until the listener unsubscribes', () => {
    const listener = jest.fn();
    const unsubscribe = subscribeToAppKinds(listener);

    addKinds([appKind('Gadget', 'Gadget')]);
    // Grafana serves dashboards itself, so this adds nothing
    addKinds([{ ...appKind('Dashboard', 'Plugin dashboard'), group: 'dashboard.grafana.app' }]);
    expect(listener).toHaveBeenCalledTimes(1);

    unsubscribe();
    addKinds([appKind('Gizmo', 'Gizmo')]);
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it('useKinds returns a kind that a plugin adds after the first render', () => {
    const { result } = renderHook(() => useKinds());
    const gear = appKind('Gear', 'Gear');

    act(() => addKinds([gear]));

    expect(result.current).toContain(gear);
  });
});
