import { HttpResponse, http } from 'msw';

import { OrgRole } from '@grafana/data';
import { config, invalidateAPIDiscovery } from '@grafana/runtime';
import { setAPIDiscoveryForTesting } from '@grafana/runtime/internal';
import server from '@grafana/test-utils/server';
import { type SupportedResource } from 'app/api/clients/provisioning/v0alpha1';
import { addKinds, CORE_KINDS, findKind } from 'app/core/kinds/coreKinds';

import { pluginKind } from '../mocks/factories';
import { setupProvisioningMswServer } from '../mocks/server';

import {
  findGitSyncKind,
  getMigratableKinds,
  isResourceKindAvailable,
  listKind,
  readImmediateParent,
} from './resourceKinds';

describe('Git Sync kinds', () => {
  it('finds the details of each kind provisioning manages by its registry row', () => {
    const { folder, dashboard, playlist, librarypanel, repository, connection, datasource } = CORE_KINDS;
    for (const kind of [folder, dashboard, playlist, librarypanel, repository, connection, datasource]) {
      expect(findGitSyncKind(kind)).toBeDefined();
    }
    expect(findGitSyncKind(CORE_KINDS.notebook)).toBeUndefined();
    expect(findGitSyncKind(pluginKind)).toBeUndefined();
  });

  // They are configuration, not content: the Migrate flow must never offer to move them.
  it('never enumerates provisioning kinds for migration', async () => {
    expect(await listKind(CORE_KINDS.repository, { dispatch: jest.fn() })).toEqual([]);
    expect(await listKind(CORE_KINDS.connection, { dispatch: jest.fn() })).toEqual([]);
  });

  it('fails to list a kind provisioning does not manage', async () => {
    await expect(listKind(pluginKind, { dispatch: jest.fn() })).rejects.toThrow();
  });

  it('finds the details of a copy of a kind', () => {
    expect(findGitSyncKind({ ...CORE_KINDS.playlist })).toBe(findGitSyncKind(CORE_KINDS.playlist));
  });

  it('carries a list-cache invalidation action only for kinds committed through the shared drawer', () => {
    // Playlists commit via SaveProvisionedResourceDrawer and must refresh their list afterwards;
    // dashboards/folders use their own forms, so they don't carry an invalidation action.
    expect(findGitSyncKind(CORE_KINDS.playlist)?.invalidateListTags?.()).toMatchObject({ type: expect.any(String) });
    expect(findGitSyncKind(CORE_KINDS.folder)?.invalidateListTags).toBeUndefined();
    expect(findGitSyncKind(CORE_KINDS.dashboard)?.invalidateListTags).toBeUndefined();
    expect(findGitSyncKind(CORE_KINDS.librarypanel)?.invalidateListTags).toBeUndefined();
  });
});

describe('isResourceKindAvailable', () => {
  it('only reports kinds present and not disabled', () => {
    const available: SupportedResource[] = [
      { group: 'dashboard.grafana.app', kind: 'Dashboard' },
      { group: 'folder.grafana.app', kind: 'Folder', disabled: true },
      // Playlists ship declared-but-disabled until the backend can round-trip them.
      { group: 'playlist.grafana.app', kind: 'Playlist', disabled: true },
    ];

    expect(isResourceKindAvailable(CORE_KINDS.dashboard, available)).toBe(true);
    expect(isResourceKindAvailable(CORE_KINDS.folder, available)).toBe(false);
    expect(isResourceKindAvailable(CORE_KINDS.playlist, available)).toBe(false);
  });

  it('reports no kind when none are declared', () => {
    expect(isResourceKindAvailable(CORE_KINDS.dashboard, [])).toBe(false);
  });

  it('matches on group/kind, not object identity', () => {
    const available: SupportedResource[] = [{ group: 'dashboard.grafana.app', kind: 'Dashboard' }];
    // A separate object with the same group/kind as the registry entry.
    const equivalent = { ...CORE_KINDS.dashboard };

    expect(isResourceKindAvailable(equivalent, available)).toBe(true);
  });

  it('reports a listed kind that the registry does not have', () => {
    const gadget = { ...CORE_KINDS.playlist, group: 'gadgets.ext.grafana.app', kind: 'Gadget' };

    expect(isResourceKindAvailable(gadget, [{ group: gadget.group, kind: gadget.kind }])).toBe(true);
  });
});

describe('readImmediateParent', () => {
  it('treats a missing location as root (no parent)', () => {
    // DashboardQueryResult.location is optional — a folderless dashboard yields
    // undefined, which must not throw.
    expect(readImmediateParent(undefined)).toBeUndefined();
  });

  it('treats empty and the literal "general" UID as root', () => {
    expect(readImmediateParent('')).toBeUndefined();
    expect(readImmediateParent('   ')).toBeUndefined();
    expect(readImmediateParent('general')).toBeUndefined();
  });

  it('returns the trimmed parent folder UID otherwise', () => {
    expect(readImmediateParent(' team-a ')).toBe('team-a');
  });
});

describe('getMigratableKinds', () => {
  it('returns only the always-available base (dashboards) when availableResources is unset', () => {
    // Folders are excluded (the container others nest under); playlists and
    // library panels are gated and not in the static base.
    expect(getMigratableKinds(undefined).map((k) => k.kind)).toEqual(['Dashboard']);
  });

  it('adds a kind once the backend reports it available', () => {
    const kinds = getMigratableKinds([
      { group: 'dashboard.grafana.app', kind: 'Dashboard' },
      { group: 'playlist.grafana.app', kind: 'Playlist' },
    ]);
    expect(kinds.map((k) => k.kind).sort()).toEqual(['Dashboard', 'Playlist']);
  });

  it('never includes folders, even when available', () => {
    const kinds = getMigratableKinds([{ group: 'folder.grafana.app', kind: 'Folder' }]);
    expect(kinds.some((k) => k.kind === 'Folder')).toBe(false);
  });

  it('honors the backend set once loaded — even dashboards are dropped when disabled or omitted', () => {
    // Once availableResources is populated it is authoritative for every kind,
    // including the otherwise always-available base, so an overridden
    // [provisioning] resources config that disables or omits dashboards excludes
    // them from the migrate UI.
    expect(
      getMigratableKinds([{ group: 'dashboard.grafana.app', kind: 'Dashboard', disabled: true }]).map((k) => k.kind)
    ).toEqual([]);
    expect(getMigratableKinds([{ group: 'playlist.grafana.app', kind: 'Playlist' }]).map((k) => k.kind)).toEqual([
      'Playlist',
    ]);
  });
});

// Data sources are the one kind whose registry `group` is a storage collection rather than a served
// group: each plugin serves its own `{plugin}.datasource.grafana.app`, and that is what the backend
// reports for an individual resource, in availableResources and on a job result row.
describe('collection groups', () => {
  const testdata = 'grafana-testdata-datasource.datasource.grafana.app';

  it('is available and migratable when the backend declares any plugin group', () => {
    const available: SupportedResource[] = [{ group: testdata, kind: 'DataSource' }];

    expect(isResourceKindAvailable(CORE_KINDS.datasource, available)).toBe(true);
    expect(getMigratableKinds(available).map((k) => k.kind)).toEqual(['DataSource']);
  });

  it('is unavailable when the declared plugin group is disabled', () => {
    const available: SupportedResource[] = [{ group: testdata, kind: 'DataSource', disabled: true }];

    expect(isResourceKindAvailable(CORE_KINDS.datasource, available)).toBe(false);
    expect(getMigratableKinds(available)).toEqual([]);
  });
});

describe('listing a collection kind', () => {
  setupProvisioningMswServer();

  // Discovery asks the server only when there is a user session.
  const originalUser = config.bootData.user;
  beforeEach(() => {
    config.bootData.user = { ...originalUser, isSignedIn: true, orgRole: OrgRole.Viewer };
  });
  afterEach(() => {
    config.bootData.user = originalUser;
  });

  interface ServedGroup {
    name: string;
    /** In the order the server prefers them. */
    versions: string[];
    preferredVersion?: string;
    /** The resources of each version, in the order the aggregated list names the versions. */
    resources: Array<{ version: string; resource: string }>;
  }

  // Groups answer from setAPIDiscoveryForTesting(); the aggregated `/apis` list answers the resources.
  function servedGroups(groups: ServedGroup[]) {
    setAPIDiscoveryForTesting(
      groups.map(({ name, versions, preferredVersion }) => ({
        group: name,
        versions,
        preferredVersion: preferredVersion ?? versions[0],
      }))
    );
    return http.get('/apis', () =>
      HttpResponse.json({
        items: groups.map(({ name, resources }) => ({
          metadata: { name },
          versions: resources.map(({ version, resource }) => ({
            version,
            resources: [{ resource, responseKind: {}, scope: 'Namespaced', verbs: ['list'] }],
          })),
        })),
      })
    );
  }

  function discovery(groups: Array<{ name: string; version: string; resource: string }>) {
    return servedGroups(
      groups.map(({ name, version, resource }) => ({ name, versions: [version], resources: [{ version, resource }] }))
    );
  }

  function datasources(group: string, version: string, names: string[], spec: Record<string, unknown> = {}) {
    return http.get(`/apis/${group}/${version}/namespaces/:namespace/datasources`, () =>
      HttpResponse.json({ items: names.map((name) => ({ metadata: { name }, spec: { title: name, ...spec } })) })
    );
  }

  const bothServed = () =>
    server.use(
      discovery([
        { name: 'prometheus.datasource.grafana.app', version: 'v0alpha1', resource: 'datasources' },
        { name: 'loki.datasource.grafana.app', version: 'v1beta1', resource: 'datasources' },
        // Neither a member of the collection nor, for the second, a server for the kind.
        { name: 'dashboard.grafana.app', version: 'v1beta1', resource: 'dashboards' },
        { name: 'other.datasource.grafana.app', version: 'v0alpha1', resource: 'connections' },
      ]),
      datasources('prometheus.datasource.grafana.app', 'v0alpha1', ['prom']),
      datasources('loki.datasource.grafana.app', 'v1beta1', ['logs'])
    );

  const prom = { uid: 'prom', title: 'prom', managed: false, group: 'prometheus.datasource.grafana.app' };
  const logs = { uid: 'logs', title: 'logs', managed: false, group: 'loki.datasource.grafana.app' };

  function list(availableResources?: SupportedResource[]) {
    return listKind(CORE_KINDS.datasource, { dispatch: jest.fn(), availableResources });
  }

  it('lists the members of every group discovery serves the kind under', async () => {
    bothServed();

    // Each member carries the group that serves it, which is how a job addresses it.
    await expect(list([{ group: 'datasource.grafana.app', kind: 'DataSource' }])).resolves.toEqual([prom, logs]);
  });

  it('lists every served member before settings declare which ones provisioning acts on', async () => {
    bothServed();

    await expect(list(undefined)).resolves.toEqual([prom, logs]);
  });

  // A member declared on its own reaches the frontend verbatim: only a wildcard pattern is reported
  // as its collection. Enumerating a member provisioning does not act on would offer it for
  // migration and have the job reject the reference.
  it('lists only the member declared, when the collection itself is not', async () => {
    bothServed();

    await expect(list([{ group: 'prometheus.datasource.grafana.app', kind: 'DataSource' }])).resolves.toEqual([prom]);
  });

  it('leaves out a member disabled on its own inside an enabled collection', async () => {
    bothServed();

    await expect(
      list([
        { group: 'datasource.grafana.app', kind: 'DataSource' },
        { group: 'loki.datasource.grafana.app', kind: 'DataSource', disabled: true },
      ])
    ).resolves.toEqual([prom]);
  });

  it('lists a member enabled on its own inside a disabled collection', async () => {
    bothServed();

    await expect(
      list([
        { group: 'datasource.grafana.app', kind: 'DataSource', disabled: true },
        { group: 'loki.datasource.grafana.app', kind: 'DataSource' },
      ])
    ).resolves.toEqual([logs]);
  });

  // Classic file provisioning marks a data source read-only and leaves no manager annotation, so
  // the annotation check alone would offer a resource no write can take over.
  it('reports a read-only member as managed, keeping it out of migration', async () => {
    server.use(
      discovery([{ name: 'prometheus.datasource.grafana.app', version: 'v0alpha1', resource: 'datasources' }]),
      datasources('prometheus.datasource.grafana.app', 'v0alpha1', ['file-prom'], { readOnly: true })
    );

    await expect(list([{ group: 'datasource.grafana.app', kind: 'DataSource' }])).resolves.toEqual([
      { uid: 'file-prom', title: 'file-prom', managed: true, group: 'prometheus.datasource.grafana.app' },
    ]);
  });

  it('lists nothing when no group serves the collection', async () => {
    server.use(discovery([{ name: 'dashboard.grafana.app', version: 'v1beta1', resource: 'dashboards' }]));

    await expect(list([{ group: 'datasource.grafana.app', kind: 'DataSource' }])).resolves.toEqual([]);
  });

  it('lists each member through its preferred version, or the first version that serves the kind', async () => {
    server.use(
      servedGroups([
        {
          name: 'prometheus.datasource.grafana.app',
          versions: ['v1', 'v0alpha1'],
          resources: [
            { version: 'v1', resource: 'datasources' },
            { version: 'v0alpha1', resource: 'datasources' },
          ],
        },
        {
          name: 'loki.datasource.grafana.app',
          versions: ['v1beta1', 'v0alpha1'],
          resources: [
            { version: 'v1beta1', resource: 'connections' },
            { version: 'v0alpha1', resource: 'datasources' },
          ],
        },
      ]),
      datasources('prometheus.datasource.grafana.app', 'v1', ['prom']),
      datasources('loki.datasource.grafana.app', 'v0alpha1', ['logs'])
    );

    await expect(list([{ group: 'datasource.grafana.app', kind: 'DataSource' }])).resolves.toEqual([prom, logs]);
  });

  // The aggregated list does not promise any order, so the group's own answer decides.
  it('picks the version from the group, not from the order of the resource list', async () => {
    server.use(
      servedGroups([
        {
          name: 'prometheus.datasource.grafana.app',
          versions: ['v0alpha1', 'v1'],
          preferredVersion: 'v1',
          resources: [
            { version: 'v0alpha1', resource: 'datasources' },
            { version: 'v1', resource: 'datasources' },
          ],
        },
        {
          name: 'loki.datasource.grafana.app',
          versions: ['v1beta1', 'v0alpha2', 'v0alpha1'],
          resources: [
            { version: 'v0alpha1', resource: 'datasources' },
            { version: 'v0alpha2', resource: 'datasources' },
          ],
        },
      ]),
      datasources('prometheus.datasource.grafana.app', 'v1', ['prom']),
      datasources('loki.datasource.grafana.app', 'v0alpha2', ['logs'])
    );

    await expect(list([{ group: 'datasource.grafana.app', kind: 'DataSource' }])).resolves.toEqual([prom, logs]);
  });

  it('lists a member through the version the resource list names when its group is unknown', async () => {
    server.use(
      discovery([{ name: 'prometheus.datasource.grafana.app', version: 'v0alpha1', resource: 'datasources' }]),
      datasources('prometheus.datasource.grafana.app', 'v0alpha1', ['prom'])
    );
    setAPIDiscoveryForTesting([]);

    await expect(list([{ group: 'datasource.grafana.app', kind: 'DataSource' }])).resolves.toEqual([prom]);
  });

  it('skips a member provisioning does not act on, without listing it', async () => {
    const listedGroups: string[] = [];
    server.use(
      discovery([
        { name: 'prometheus.datasource.grafana.app', version: 'v0alpha1', resource: 'datasources' },
        { name: 'loki.datasource.grafana.app', version: 'v1beta1', resource: 'datasources' },
      ]),
      http.get('/apis/:group/:version/namespaces/:namespace/datasources', ({ params }) => {
        listedGroups.push(String(params.group));
        return HttpResponse.json({ items: [{ metadata: { name: 'prom' }, spec: { title: 'prom' } }] });
      })
    );

    await expect(
      list([
        { group: 'datasource.grafana.app', kind: 'DataSource' },
        { group: 'loki.datasource.grafana.app', kind: 'DataSource', disabled: true },
      ])
    ).resolves.toEqual([prom]);
    expect(listedGroups).toEqual(['prometheus.datasource.grafana.app']);
  });

  // A rejection reports the kind as failed to list, so the Migrate table doesn't look complete without it.
  it('fails when discovery cannot answer', async () => {
    invalidateAPIDiscovery();
    server.use(http.get('/apis', () => HttpResponse.json({ message: 'unavailable' }, { status: 503 })));

    await expect(list([{ group: 'datasource.grafana.app', kind: 'DataSource' }])).rejects.toThrow();
  });
});

describe('plugin kinds', () => {
  const { group } = pluginKind;

  beforeAll(() => {
    addKinds([pluginKind]);
  });

  it('reports a plugin kind as available once the backend enables it', () => {
    const thing = findKind(group, 'Thing');

    expect(thing && isResourceKindAvailable(thing, [{ group, kind: 'Thing' }])).toBe(true);
  });

  it('does not offer a plugin kind for migration', () => {
    const available = [
      { group, kind: 'Thing' },
      { group: 'dashboard.grafana.app', kind: 'Dashboard' },
    ];
    expect(getMigratableKinds(available).map((info) => info.kind)).toEqual(['Dashboard']);
  });
});
