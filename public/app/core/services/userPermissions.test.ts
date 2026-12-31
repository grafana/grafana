import { config, getBackendSrv, logError } from '@grafana/runtime';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { canAddPanelToNotebook } from 'app/features/notebook/permissions';

import { buildNavTree } from '../navtree/buildNavTree';
import { NavID } from '../navtree/constants';
import { setupNavTestState } from '../navtree/test-utils';
import { findNavById } from '../navtree/utils';

import { loadUserPermissions } from './userPermissions';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
  logError: jest.fn(),
}));

const mockGet = jest.fn();

function mockResponse(result: Promise<unknown>) {
  mockGet.mockReturnValue(result);
}

describe('loadUserPermissions', () => {
  const originalSupport = config.bootData.settings.notebookFolderSupport;
  afterEach(() => {
    config.bootData.settings.notebookFolderSupport = originalSupport;
    setTestFlags();
  });

  beforeEach(() => {
    config.bootData.settings.notebookFolderSupport = false;
    jest.clearAllMocks();
    jest.mocked(getBackendSrv).mockReturnValue({ get: mockGet } as unknown as ReturnType<typeof getBackendSrv>);
  });

  it('reduces the flat action/scope list into an action-keyed map, deduping repeated actions', async () => {
    mockResponse(
      Promise.resolve({
        permissions: [
          { action: 'dashboards:read', scope: 'dashboards:uid:a' },
          { action: 'dashboards:read', scope: 'dashboards:uid:b' },
          { action: 'playlists:write', scope: '' },
        ],
      })
    );

    expect(await loadUserPermissions()).toEqual({
      'dashboards:read': true,
      'playlists:write': true,
    });
    expect(mockGet).toHaveBeenCalledWith(
      expect.stringMatching(/^\/apis\/iam\.grafana\.app\/v0alpha1\/namespaces\/.*\/users\/~\/permissions$/),
      { skipCache: true },
      undefined,
      { showErrorAlert: false }
    );
  });

  const grant = (scope: string, ...actions: string[]) => actions.map((action) => ({ action, scope }));
  const view = ['notebooks:read'];
  const edit = [...view, 'notebooks:write', 'notebooks:delete'];
  const team = 'folders:uid:team';
  it.each([
    { role: 'no notebook grants', grants: [], section: false, create: false },
    { role: 'folder viewer', grants: grant(team, ...view), section: false, create: false },
    { role: 'folder editor', grants: grant(team, ...edit, 'notebooks:create'), section: false, create: false },
    {
      role: 'org Viewer',
      grants: [...grant('notebooks:*', ...view), ...grant('folders:*', ...view)],
      section: true,
      create: false,
    },
    {
      role: 'org Editor',
      grants: [...grant('notebooks:*', ...edit), ...grant('folders:*', ...edit, 'notebooks:create')],
      section: true,
      create: true,
    },
  ])('shows usable notebook controls for $role', async ({ grants, section, create }) => {
    mockResponse(Promise.resolve({ permissions: [...grant(team, 'dashboards:read'), ...grants] }));
    const permissions = await loadUserPermissions();
    expect(permissions).toHaveProperty('dashboards:read', true);
    if (!section) {
      expect(permissions).toEqual({ 'dashboards:read': true });
    }

    setupNavTestState({
      permissions: Object.keys(permissions ?? {}),
      openFeatureFlags: { 'dashboard.notebooks': true },
    });
    const tree = buildNavTree();
    expect(findNavById(tree, NavID.dashboards)).toBeDefined();
    expect(Boolean(findNavById(tree, NavID.notebooks))).toBe(section);
    expect(Boolean(findNavById(tree, 'notebooks/new'))).toBe(create);
    expect(canAddPanelToNotebook()).toBe(create);
  });

  it.each([
    { support: false, picker: true, read: false, create: false },
    { support: true, picker: false, read: true, create: false },
    { support: true, picker: true, read: true, create: true },
    { support: undefined, picker: false, read: true, create: false },
    { support: undefined, picker: true, read: true, create: true },
  ])(
    'respects named folder grants with storage=$support and picker=$picker',
    async ({ support, picker, read, create }) => {
      config.bootData.settings.notebookFolderSupport = support;
      const openFeatureFlags = { 'dashboard.notebooks': true, 'dashboard.notebookFolders': picker };
      setTestFlags(openFeatureFlags);
      mockResponse(Promise.resolve({ permissions: grant(team, ...edit, 'notebooks:create') }));
      const permissions = await loadUserPermissions();
      expect(permissions).not.toBeNull();
      for (const action of edit) {
        expect(Boolean(permissions?.[action])).toBe(read);
      }
      setupNavTestState({ permissions: Object.keys(permissions ?? {}), openFeatureFlags });
      const tree = buildNavTree();
      expect(Boolean(findNavById(tree, NavID.notebooks))).toBe(read);
      expect(Boolean(findNavById(tree, 'notebooks/new'))).toBe(create);
      expect(canAddPanelToNotebook()).toBe(read);
    }
  );

  it.each([false, true, undefined])(
    'keeps General grants during the root transition with storage=%s',
    async (support) => {
      config.bootData.settings.notebookFolderSupport = support;
      mockResponse(Promise.resolve({ permissions: grant('folders:uid:general', ...edit, 'notebooks:create') }));
      expect(await loadUserPermissions()).toEqual({
        'notebooks:read': true,
        'notebooks:write': true,
        'notebooks:delete': true,
        'notebooks:create': true,
      });
    }
  );

  it('keeps direct notebook grants and creation in General alongside named folder grants', async () => {
    mockResponse(
      Promise.resolve({
        permissions: [
          { action: 'notebooks:read', scope: 'folders:uid:team' },
          { action: 'notebooks:read', scope: 'notebooks:uid:one' },
          { action: 'notebooks:create', scope: 'folders:uid:general' },
          { action: 'notebooks:create', scope: 'folders:uid:team' },
          { action: 'notebooks:write', scope: 'notebooks:*' },
          { action: 'notebooks:delete', scope: 'folders:*' },
        ],
      })
    );

    expect(await loadUserPermissions()).toEqual({
      'notebooks:read': true,
      'notebooks:create': true,
      'notebooks:write': true,
      'notebooks:delete': true,
    });
  });

  // A successful response with no permissions is the real answer, so it stays an
  // empty map — only a failed request resolves to null.
  it('returns an empty map for an empty response', async () => {
    mockResponse(Promise.resolve({ permissions: [] }));
    expect(await loadUserPermissions()).toEqual({});
  });

  // backendSrv rejects with a FetchError carrying the message under data rather
  // than an Error instance, so it has to be extracted from that shape.
  it('returns null and logs the error message when the request fails', async () => {
    mockResponse(Promise.reject({ status: 500, data: { message: 'authz exploded' } }));

    expect(await loadUserPermissions()).toBeNull();
    expect(logError).toHaveBeenCalledWith(expect.objectContaining({ message: 'authz exploded' }));
  });

  it('falls back to a generic message when the error carries none', async () => {
    mockResponse(Promise.reject({ status: 500 }));

    expect(await loadUserPermissions()).toBeNull();
    expect(logError).toHaveBeenCalledWith(expect.objectContaining({ message: 'Failed to load user permissions' }));
  });
});
