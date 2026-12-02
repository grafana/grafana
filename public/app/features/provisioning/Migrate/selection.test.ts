import { resourceKindInfos } from '../utils/resourceKinds';

import { type FolderRow } from './hooks/useMigrationData';
import { resolveSelection } from './selection';

function folder(uid: string, dashboardUids: string[]): FolderRow {
  const directResources = dashboardUids.map((d) => ({ uid: d, title: d, kind: resourceKindInfos.dashboard }));
  return {
    uid,
    title: uid,
    path: [],
    resourceCount: directResources.length,
    directResources,
  };
}

// A synthetic folder grouping playlists, mirroring how Migrate.tsx surfaces
// folder-less kinds.
function playlistFolder(uid: string, playlistUids: string[]): FolderRow {
  const directResources = playlistUids.map((p) => ({ uid: p, title: p, kind: resourceKindInfos.playlist }));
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
    kind: resourceKindInfos.datasource,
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

describe('resolveSelection', () => {
  const folders = [folder('a', ['a1', 'a2']), folder('b', ['b1'])];

  it('returns an empty selection when nothing is picked', () => {
    const result = resolveSelection(folders, new Set());
    expect(result.folders).toBe(0);
    expect(result.resources).toEqual([]);
  });

  it('cascades a selected folder to the dashboards directly inside it', () => {
    const result = resolveSelection(folders, new Set(['a']));

    expect(result.folders).toBe(1);
    expect(result.resources).toHaveLength(2);
    expect(result.resources.map((r) => r.name).sort()).toEqual(['a1', 'a2']);
    expect(result.resources[0]).toMatchObject({ group: 'dashboard.grafana.app', kind: 'Dashboard' });
  });

  it('adds the resources of every selected folder', () => {
    const result = resolveSelection(folders, new Set(['a', 'b']));

    expect(result.folders).toBe(2);
    expect(result.resources.map((r) => r.name).sort()).toEqual(['a1', 'a2', 'b1']);
  });

  it('resolves each resource ref from its own kind', () => {
    const withPlaylists = [...folders, playlistFolder('playlists', ['p1', 'p2'])];

    const result = resolveSelection(withPlaylists, new Set(['a', 'playlists']));

    expect(result.folders).toBe(2);
    expect(result.resources).toHaveLength(4);
    const playlistRefs = result.resources.filter((r) => r.kind === 'Playlist');
    expect(playlistRefs.map((r) => r.name).sort()).toEqual(['p1', 'p2']);
    expect(playlistRefs[0]).toMatchObject({ group: 'playlist.grafana.app', kind: 'Playlist' });
  });

  it('cascades a selected playlists folder to all its playlists', () => {
    const withPlaylists = [...folders, playlistFolder('playlists', ['p1', 'p2'])];

    const result = resolveSelection(withPlaylists, new Set(['playlists']));

    expect(result.folders).toBe(1);
    expect(result.resources.map((r) => r.name).sort()).toEqual(['p1', 'p2']);
    expect(result.resources.every((r) => r.kind === 'Playlist')).toBe(true);
  });

  it('does not conflate a dashboard and a playlist that share a name', () => {
    // A dashboard and a playlist can legitimately share the name "shared" since
    // k8s names are unique only within a kind.
    const withClash = [folder('f', ['shared']), playlistFolder('playlists', ['shared'])];

    const result = resolveSelection(withClash, new Set(['f']));

    // Only the dashboard's folder is selected; the same-named playlist must not be pulled in.
    expect(result.resources).toEqual([{ name: 'shared', group: 'dashboard.grafana.app', kind: 'Dashboard' }]);
  });

  // The collection group no API server serves would be rejected by the export job's admission, so
  // the ref has to carry the group the resource was listed through.
  it('refs a collection member by the group serving it', () => {
    const datasources = datasourceFolder([
      { uid: 'prom', group: 'prometheus.datasource.grafana.app' },
      { uid: 'logs', group: 'loki.datasource.grafana.app' },
    ]);

    const result = resolveSelection([datasources], new Set(['datasources']));
    expect(result.resources).toEqual([
      { name: 'prom', group: 'prometheus.datasource.grafana.app', kind: 'DataSource' },
      { name: 'logs', group: 'loki.datasource.grafana.app', kind: 'DataSource' },
    ]);
  });

  it('falls back to the registry group for a kind served under it', () => {
    // Playlists carry no per-resource group, so the ref comes from the kind.
    const result = resolveSelection([playlistFolder('playlists', ['p1'])], new Set(['playlists']));

    expect(result.resources).toEqual([{ name: 'p1', group: 'playlist.grafana.app', kind: 'Playlist' }]);
  });
});
