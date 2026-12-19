import { CORE_KINDS } from 'app/core/kinds/coreKinds';
import { GENERAL_FOLDER_UID } from 'app/features/search/constants';

import { type FolderRow } from './hooks/useMigrationData';
import { resolveSelection, updateSelectedFolders } from './selection';
import { type FolderRef } from './unsupported';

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
  const allFolders: FolderRef[] = [{ uid: 'a' }, { uid: 'b' }];

  it('returns an empty selection when nothing is picked', () => {
    const result = resolveSelection(folders, new Set(), allFolders);
    expect(result.folders).toBe(0);
    expect(result.resources).toEqual([]);
    expect(result.resourceCount).toBe(0);
  });

  it('sends a selected folder as a folder ref, not its resources', () => {
    const result = resolveSelection(folders, new Set(['a']), allFolders);

    expect(result.folders).toBe(1);
    expect(result.resources).toEqual([folderRef('a')]);
    expect(result.resourceCount).toBe(2);
  });

  it('sends a folder ref for every selected folder', () => {
    const result = resolveSelection(folders, new Set(['a', 'b']), allFolders);

    expect(result.folders).toBe(2);
    expect(result.resources).toEqual([folderRef('a'), folderRef('b')]);
    expect(result.resourceCount).toBe(3);
  });

  describe('nested folders', () => {
    // a
    // └── b
    //     └── c
    const nested = [folder('a', ['a1']), folder('b', ['b1'], 'a'), folder('c', ['c1', 'c2'], 'b')];
    const nestedFolders: FolderRef[] = [{ uid: 'a' }, { uid: 'b', parentUid: 'a' }, { uid: 'c', parentUid: 'b' }];

    it('leaves out a folder whose parent is selected', () => {
      const result = resolveSelection(nested, new Set(['a', 'b', 'c']), nestedFolders);

      expect(result.resources).toEqual([folderRef('a')]);
      expect(result.resourceCount).toBe(4);
    });

    it('leaves out a folder whose grandparent is selected, when the parent has no resources', () => {
      // b only holds subfolders, so it has no row and cannot be selected on its own.
      const withContainer = [folder('a', ['a1']), folder('c', ['c1'], 'b')];

      const result = resolveSelection(withContainer, new Set(['a', 'c']), nestedFolders);

      expect(result.resources).toEqual([folderRef('a')]);
    });

    it('sends the topmost selected folder when the ones above are not selected', () => {
      const result = resolveSelection(nested, new Set(['b', 'c']), nestedFolders);

      expect(result.resources).toEqual([folderRef('b')]);
    });

    it('sends a folder whose parent is not selected', () => {
      const result = resolveSelection(nested, new Set(['c']), nestedFolders);

      expect(result.resources).toEqual([folderRef('c')]);
    });

    describe('a folder with no resources of its own', () => {
      // users
      // ├── april
      // └── nick
      const users = [folder('april', ['a1', 'a2'], 'users'), folder('nick', ['n1'], 'users')];
      const usersFolders: FolderRef[] = [
        { uid: 'users' },
        { uid: 'april', parentUid: 'users' },
        { uid: 'nick', parentUid: 'users' },
      ];

      it('is sent as one folder ref when everything beneath it is selected', () => {
        const result = resolveSelection(users, new Set(['april', 'nick']), usersFolders);

        expect(result.resources).toEqual([folderRef('users')]);
        expect(result.resourceCount).toBe(3);
      });

      it('is not sent when only some of the folders beneath it are selected', () => {
        const result = resolveSelection(users, new Set(['april']), usersFolders);

        expect(result.resources).toEqual([folderRef('april')]);
      });

      it('is sent in place of the folders beneath it, at the highest level that is fully selected', () => {
        const deep = [folder('april', ['a1'], 'team')];
        const deepFolders: FolderRef[] = [
          { uid: 'users' },
          { uid: 'team', parentUid: 'users' },
          { uid: 'april', parentUid: 'team' },
        ];

        const result = resolveSelection(deep, new Set(['april']), deepFolders);

        expect(result.resources).toEqual([folderRef('users')]);
      });
    });

    it('sends a folder ref for a folder that is missing from the folder list', () => {
      const result = resolveSelection([folder('a', ['a1'])], new Set(['a']), []);

      expect(result.resources).toEqual([folderRef('a')]);
    });

    it('does not loop on a folder list with a parent cycle', () => {
      const cyclic: FolderRef[] = [
        { uid: 'a', parentUid: 'b' },
        { uid: 'b', parentUid: 'a' },
      ];

      const result = resolveSelection([folder('a', ['a1'])], new Set(['a']), cyclic);

      expect(result.resources).toContainEqual(folderRef('a'));
    });
  });

  describe('resources outside a folder', () => {
    it('sends the root resources one by one, because the job does not accept the root folder', () => {
      const root = folder(GENERAL_FOLDER_UID, ['r1', 'r2']);

      const result = resolveSelection([root], new Set([GENERAL_FOLDER_UID]), allFolders);

      expect(result.resources).toEqual([
        { name: 'r1', group: 'dashboard.grafana.app', kind: 'Dashboard' },
        { name: 'r2', group: 'dashboard.grafana.app', kind: 'Dashboard' },
      ]);
      expect(result.resourceCount).toBe(2);
    });

    it('sends the root resources one by one even if the folder list holds a general folder', () => {
      const root = folder(GENERAL_FOLDER_UID, ['r1']);

      const result = resolveSelection([root], new Set([GENERAL_FOLDER_UID]), [{ uid: GENERAL_FOLDER_UID }]);

      expect(result.resources).toEqual([{ name: 'r1', group: 'dashboard.grafana.app', kind: 'Dashboard' }]);
    });

    it('combines folder refs with the resources of the root and kind rows', () => {
      const withPlaylists = [...folders, folder(GENERAL_FOLDER_UID, ['r1']), playlistFolder('playlists', ['p1'])];

      const result = resolveSelection(withPlaylists, new Set(['a', GENERAL_FOLDER_UID, 'playlists']), allFolders);

      expect(result.resources).toEqual([
        folderRef('a'),
        { name: 'r1', group: 'dashboard.grafana.app', kind: 'Dashboard' },
        { name: 'p1', group: 'playlist.grafana.app', kind: 'Playlist' },
      ]);
      expect(result.resourceCount).toBe(4);
    });

    it('sends all the playlists of a selected playlists row', () => {
      const withPlaylists = [...folders, playlistFolder('playlists', ['p1', 'p2'])];

      const result = resolveSelection(withPlaylists, new Set(['playlists']), allFolders);

      expect(result.folders).toBe(1);
      expect(result.resources.map((r) => r.name).sort()).toEqual(['p1', 'p2']);
      expect(result.resources.every((r) => r.kind === 'Playlist')).toBe(true);
    });

    it('does not conflate a dashboard and a playlist that share a name', () => {
      // A dashboard and a playlist can legitimately share the name "shared" since
      // k8s names are unique only within a kind.
      const withClash = [folder('f', ['shared']), playlistFolder('playlists', ['shared'])];

      const result = resolveSelection(withClash, new Set(['playlists']), [{ uid: 'f' }]);

      expect(result.resources).toEqual([{ name: 'shared', group: 'playlist.grafana.app', kind: 'Playlist' }]);
    });

    // The collection group no API server serves would be rejected by the export job's admission, so
    // the ref has to carry the group the resource was listed through.
    it('refs a collection member by the group serving it', () => {
      const datasources = datasourceFolder([
        { uid: 'prom', group: 'prometheus.datasource.grafana.app' },
        { uid: 'logs', group: 'loki.datasource.grafana.app' },
      ]);

      const result = resolveSelection([datasources], new Set(['datasources']), allFolders);
      expect(result.resources).toEqual([
        { name: 'prom', group: 'prometheus.datasource.grafana.app', kind: 'DataSource' },
        { name: 'logs', group: 'loki.datasource.grafana.app', kind: 'DataSource' },
      ]);
    });

    it('falls back to the registry group for a kind served under it', () => {
      // Playlists carry no per-resource group, so the ref comes from the kind.
      const result = resolveSelection([playlistFolder('playlists', ['p1'])], new Set(['playlists']), allFolders);

      expect(result.resources).toEqual([{ name: 'p1', group: 'playlist.grafana.app', kind: 'Playlist' }]);
    });
  });
});

describe('updateSelectedFolders', () => {
  // a
  // └── b
  //     └── c
  const nestedFolders: FolderRef[] = [{ uid: 'a' }, { uid: 'b', parentUid: 'a' }, { uid: 'c', parentUid: 'b' }];

  it('adds the folders when selecting', () => {
    expect(updateSelectedFolders(new Set(['a']), ['b', 'c'], true, nestedFolders)).toEqual(new Set(['a', 'b', 'c']));
  });

  it('unticks the folder and every folder above it', () => {
    const result = updateSelectedFolders(new Set(['a', 'b', 'c']), ['c'], false, nestedFolders);

    expect(result).toEqual(new Set());
  });

  it('keeps the folders beneath and beside an unticked folder', () => {
    const result = updateSelectedFolders(new Set(['a', 'b', 'c', 'd']), ['b'], false, [...nestedFolders, { uid: 'd' }]);

    expect(result).toEqual(new Set(['c', 'd']));
  });

  it('does not loop on a folder list with a parent cycle', () => {
    const cyclic: FolderRef[] = [
      { uid: 'a', parentUid: 'b' },
      { uid: 'b', parentUid: 'a' },
    ];

    expect(updateSelectedFolders(new Set(['a', 'b']), ['a'], false, cyclic)).toEqual(new Set());
  });
});
