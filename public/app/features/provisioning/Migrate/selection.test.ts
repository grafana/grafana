import { CORE_KINDS } from 'app/core/kinds/coreKinds';
import { GENERAL_FOLDER_UID } from 'app/features/search/constants';

import { type FolderRow } from './hooks/useMigrationData';
import { resolveSelection } from './selection';

function folder(uid: string, dashboardUids: string[], parentUid?: string): FolderRow {
  const directResources = dashboardUids.map((d) => ({ uid: d, title: d, kind: CORE_KINDS.dashboard }));
  return {
    uid,
    title: uid,
    path: [],
    parentUid,
    resourceCount: directResources.length,
    directResources,
  };
}

// A synthetic folder grouping playlists, mirroring how Migrate.tsx surfaces
// folder-less kinds.
function playlistFolder(uid: string, playlistUids: string[]): FolderRow {
  const directResources = playlistUids.map((p) => ({ uid: p, title: p, kind: CORE_KINDS.playlist }));
  return {
    uid,
    title: 'Playlists',
    path: [],
    resourceCount: directResources.length,
    directResources,
  };
}

// Every data source plugin serves its own API group, so a row carries the group that serves it
// rather than the collection the registry entry names.
function datasourceFolder(members: Array<{ uid: string; group: string }>): FolderRow {
  const directResources = members.map(({ uid, group }) => ({
    uid,
    title: uid,
    kind: CORE_KINDS.datasource,
    group,
  }));
  return {
    uid: 'datasources',
    title: 'Data sources',
    path: [],
    resourceCount: directResources.length,
    directResources,
  };
}

const folderRef = (name: string) => ({ name, group: 'folder.grafana.app', kind: 'Folder' });

describe('resolveSelection', () => {
  const folders = [folder('a', ['a1', 'a2']), folder('b', ['b1'])];

  it('returns an empty selection when nothing is picked', () => {
    const result = resolveSelection(folders, [], new Set());
    expect(result.folders).toBe(0);
    expect(result.resources).toEqual([]);
    expect(result.resourceCount).toBe(0);
  });

  it('sends a selected folder as a folder ref, not its resources', () => {
    const result = resolveSelection(folders, [], new Set(['a']));

    expect(result.folders).toBe(1);
    expect(result.resources).toEqual([folderRef('a')]);
    expect(result.resourceCount).toBe(2);
  });

  it('sends a folder ref for every selected folder', () => {
    const result = resolveSelection(folders, [], new Set(['a', 'b']));

    expect(result.folders).toBe(2);
    expect(result.resources).toEqual([folderRef('a'), folderRef('b')]);
    expect(result.resourceCount).toBe(3);
  });

  describe('nested folders', () => {
    // a
    // ├── b
    // └── c
    //     └── d
    const tree = [
      folder('a', ['a1']),
      folder('b', ['b1'], 'a'),
      folder('c', ['c1'], 'a'),
      folder('d', ['d1', 'd2'], 'c'),
    ];

    it('sends only the topmost folder when everything beneath it is selected', () => {
      const result = resolveSelection(tree, [], new Set(['a', 'b', 'c', 'd']));

      expect(result.resources).toEqual([folderRef('a')]);
      expect(result.folders).toBe(4);
      expect(result.resourceCount).toBe(5);
    });

    it('sends selected subfolders as top-level folders, without the folder above them', () => {
      const result = resolveSelection(tree, [], new Set(['b', 'c', 'd']));

      expect(result.resources).toEqual([folderRef('b'), folderRef('c')]);
    });

    it('sends a folder whose parent is not selected', () => {
      const result = resolveSelection(tree, [], new Set(['d']));

      expect(result.resources).toEqual([folderRef('d')]);
    });

    it('sends one folder ref for a selected folder, whichever subfolders are selected', () => {
      const result = resolveSelection(tree, [], new Set(['a', 'c', 'd']));

      expect(result.resources).toEqual([folderRef('a')]);
      expect(result.folders).toBe(4);
      expect(result.resourceCount).toBe(5);
    });

    it('counts the whole subtree of a selected folder whose subfolders are not selected', () => {
      const result = resolveSelection(tree, [], new Set(['c']));

      expect(result.resources).toEqual([folderRef('c')]);
      expect(result.folders).toBe(2);
      expect(result.resourceCount).toBe(3);
    });

    describe('a folder with no resources of its own', () => {
      // users
      // ├── april
      // └── nick
      const users = [folder('april', ['a1', 'a2'], 'users'), folder('nick', ['n1'], 'users')];
      const usersContainer: FolderRow[] = [
        { uid: 'users', title: 'users', path: [], resourceCount: 0, directResources: [] },
      ];

      it('is sent as one folder ref when it and everything beneath it is selected', () => {
        const result = resolveSelection(users, usersContainer, new Set(['users', 'april', 'nick']));

        expect(result.resources).toEqual([folderRef('users')]);
        expect(result.resourceCount).toBe(3);
      });

      it('is not sent when only the folders beneath it are selected', () => {
        const result = resolveSelection(users, usersContainer, new Set(['april', 'nick']));

        expect(result.resources).toEqual([folderRef('april'), folderRef('nick')]);
      });

      it('is not sent when only some of the folders beneath it are selected', () => {
        const result = resolveSelection(users, usersContainer, new Set(['april']));

        expect(result.resources).toEqual([folderRef('april')]);
      });

      it('is sent as one folder ref when it is the only folder selected', () => {
        const result = resolveSelection(users, usersContainer, new Set(['users']));

        expect(result.resources).toEqual([folderRef('users')]);
        expect(result.resourceCount).toBe(3);
      });
    });

    it('sends a folder ref for a folder whose parent is missing from the table', () => {
      const result = resolveSelection([folder('a', ['a1'], 'ghost')], [], new Set(['a']));

      expect(result.resources).toEqual([folderRef('a')]);
    });

    it('does not loop on folders with a parent cycle', () => {
      const cyclic = [folder('a', ['a1'], 'b'), folder('b', ['b1'], 'a')];

      const result = resolveSelection(cyclic, [], new Set(['a', 'b']));

      expect(result.resources).toHaveLength(1);
      expect(result.resources[0].kind).toBe('Folder');
    });
  });

  describe('resources outside a folder', () => {
    it('sends the root resources one by one, because the job does not accept the root folder', () => {
      const root = folder(GENERAL_FOLDER_UID, ['r1', 'r2']);

      const result = resolveSelection([root], [], new Set([GENERAL_FOLDER_UID]));

      expect(result.resources).toEqual([
        { name: 'r1', group: 'dashboard.grafana.app', kind: 'Dashboard' },
        { name: 'r2', group: 'dashboard.grafana.app', kind: 'Dashboard' },
      ]);
      expect(result.resourceCount).toBe(2);
    });

    it('sends the root resources one by one even if the folder list holds a general folder', () => {
      const root = folder(GENERAL_FOLDER_UID, ['r1']);

      const result = resolveSelection([root], [], new Set([GENERAL_FOLDER_UID]));

      expect(result.resources).toEqual([{ name: 'r1', group: 'dashboard.grafana.app', kind: 'Dashboard' }]);
    });

    it('combines folder refs with the resources of the root and kind rows', () => {
      const withPlaylists = [...folders, folder(GENERAL_FOLDER_UID, ['r1']), playlistFolder('playlists', ['p1'])];

      const result = resolveSelection(withPlaylists, [], new Set(['a', GENERAL_FOLDER_UID, 'playlists']));

      expect(result.resources).toEqual([
        folderRef('a'),
        { name: 'r1', group: 'dashboard.grafana.app', kind: 'Dashboard' },
        { name: 'p1', group: 'playlist.grafana.app', kind: 'Playlist' },
      ]);
      expect(result.resourceCount).toBe(4);
    });

    it('sends all the playlists of a selected playlists row', () => {
      const withPlaylists = [...folders, playlistFolder('playlists', ['p1', 'p2'])];

      const result = resolveSelection(withPlaylists, [], new Set(['playlists']));

      expect(result.folders).toBe(1);
      expect(result.resources.map((r) => r.name).sort()).toEqual(['p1', 'p2']);
      expect(result.resources.every((r) => r.kind === 'Playlist')).toBe(true);
    });

    it('does not conflate a dashboard and a playlist that share a name', () => {
      // A dashboard and a playlist can legitimately share the name "shared" since
      // k8s names are unique only within a kind.
      const withClash = [folder('f', ['shared']), playlistFolder('playlists', ['shared'])];

      const result = resolveSelection(withClash, [], new Set(['playlists']));

      expect(result.resources).toEqual([{ name: 'shared', group: 'playlist.grafana.app', kind: 'Playlist' }]);
    });

    // The collection group no API server serves would be rejected by the export job's admission, so
    // the ref has to carry the group the resource was listed through.
    it('refs a collection member by the group serving it', () => {
      const datasources = datasourceFolder([
        { uid: 'prom', group: 'prometheus.datasource.grafana.app' },
        { uid: 'logs', group: 'loki.datasource.grafana.app' },
      ]);

      const result = resolveSelection([datasources], [], new Set(['datasources']));
      expect(result.resources).toEqual([
        { name: 'prom', group: 'prometheus.datasource.grafana.app', kind: 'DataSource' },
        { name: 'logs', group: 'loki.datasource.grafana.app', kind: 'DataSource' },
      ]);
    });

    it('falls back to the registry group for a kind served under it', () => {
      // Playlists carry no per-resource group, so the ref comes from the kind.
      const result = resolveSelection([playlistFolder('playlists', ['p1'])], [], new Set(['playlists']));

      expect(result.resources).toEqual([{ name: 'p1', group: 'playlist.grafana.app', kind: 'Playlist' }]);
    });
  });
});
