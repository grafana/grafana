import { type ResourceListItem } from 'app/api/clients/provisioning/v0alpha1';
import { CORE_KINDS } from 'app/core/kinds/coreKinds';

import { type TreeItem } from '../types';

import {
  buildTree,
  filterByStatusAndResources,
  filterTree,
  flattenTree,
  getIconName,
  getResourceFilterKey,
  getTreeItemKind,
  getTypeLabel,
  getStatus,
  getStatusCategory,
  mergeFilesAndResources,
} from './treeUtils';

// Mock data
const mockFileDetails = {
  path: 'dashboards/my-dashboard.json',
  size: '1234',
  hash: 'abc123def456',
};

const mockResource: ResourceListItem = {
  path: 'dashboards/my-dashboard.json',
  name: 'dashboard-uid',
  title: 'My Dashboard',
  resource: 'dashboards',
  hash: 'abc123def456',
  folder: '',
  group: 'dashboard.grafana.app',
};

const mockFolderResource: ResourceListItem = {
  path: 'dashboards',
  name: 'folder-uid',
  title: 'Dashboards Folder',
  resource: 'folders',
  hash: 'xyz789',
  folder: '',
  group: 'folder.grafana.app',
};

const mockPlaylistResource: ResourceListItem = {
  path: 'my-playlist.json',
  name: 'playlist-uid',
  title: 'My Playlist',
  resource: 'playlists',
  hash: 'pl123',
  folder: '',
  group: 'playlist.grafana.app',
};

describe('mergeFilesAndResources', () => {
  it('should merge files and resources by path', () => {
    const files = [mockFileDetails];
    const resources = [mockResource];

    const result = mergeFilesAndResources(files, resources);

    // 2 items: the file + inferred folder 'dashboards'
    expect(result).toHaveLength(2);
    const file = result.find((r) => r.path === 'dashboards/my-dashboard.json');
    expect(file?.file).toEqual(mockFileDetails);
    expect(file?.resource).toEqual(mockResource);

    const folder = result.find((r) => r.path === 'dashboards');
    expect(folder?.file).toEqual({ path: 'dashboards', hash: '' });
    expect(folder?.resource).toBeUndefined();
  });

  it('should handle files without matching resources', () => {
    const files = [{ path: 'orphan-file.json', size: '100', hash: 'hash1' }];
    const resources: ResourceListItem[] = [];

    const result = mergeFilesAndResources(files, resources);

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('orphan-file.json');
    expect(result[0].file).toBeDefined();
    expect(result[0].resource).toBeUndefined();
  });

  it('should handle resources without matching files', () => {
    const files: unknown[] = [];
    const resources = [mockResource];

    const result = mergeFilesAndResources(files, resources);

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('dashboards/my-dashboard.json');
    expect(result[0].file).toBeUndefined();
    expect(result[0].resource).toEqual(mockResource);
  });

  it('should handle empty arrays', () => {
    const result = mergeFilesAndResources([], []);

    expect(result).toHaveLength(0);
  });

  it('should filter out invalid file objects', () => {
    const files = [
      mockFileDetails,
      { invalid: 'object' }, // Missing path and hash
      null,
      undefined,
      'string',
    ];
    const resources: ResourceListItem[] = [];

    const result = mergeFilesAndResources(files, resources);

    // 2 items: the file + inferred folder 'dashboards'
    expect(result).toHaveLength(2);
    expect(result.find((r) => r.path === 'dashboards/my-dashboard.json')).toBeDefined();
    expect(result.find((r) => r.path === 'dashboards')).toBeDefined();
  });

  it('should skip resources with empty path (root)', () => {
    const files: unknown[] = [];
    const rootResource = { ...mockResource, path: '' };
    const resources = [rootResource, mockResource];

    const result = mergeFilesAndResources(files, resources);

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('dashboards/my-dashboard.json');
  });

  it('should merge a folder resource whose path has a trailing slash into the folder inferred from files', () => {
    const files = [{ path: 'dashboards/_folder.json', hash: 'meta' }];
    const folder = { ...mockFolderResource, path: 'dashboards/' };

    const result = mergeFilesAndResources(files, [folder]);

    expect(result.map((r) => r.path).sort()).toEqual(['dashboards', 'dashboards/_folder.json']);
    expect(result.find((r) => r.path === 'dashboards')?.resource).toBe(folder);
  });

  it('should keep the root folder resource with empty path', () => {
    const rootFolder = { ...mockFolderResource, path: '' };

    const result = mergeFilesAndResources([], [rootFolder, mockResource]);

    expect(result).toHaveLength(2);
    expect(result.find((r) => r.path === '')?.resource).toBe(rootFolder);
  });

  it('should handle folder in resources but not in files', () => {
    const files = [
      {
        path: 'new-dashboard-2025-10-24-NKAPX.json',
        hash: '78383507641a9fe0c6dc715bf81989c2732e84df',
      },
    ];
    const resources: ResourceListItem[] = [
      {
        path: 'new-dashboard-2025-10-24-NKAPX.json',
        group: 'dashboard.grafana.app',
        resource: 'dashboards',
        name: 'dcf20b2odenyf4d',
        hash: '78383507641a9fe0c6dc715bf81989c2732e84df',
        title: 'v2 dashboard',
        folder: 'repository-89cac64',
      },
      {
        path: 'unsynced-folder',
        group: 'folder.grafana.app',
        resource: 'folders',
        name: 'unsynced-folder-pyqothnbi8kcxjvo7tnujum7',
        hash: '',
        title: 'unsynced-folder',
        folder: 'repository-89cac64',
      },
    ];

    const result = mergeFilesAndResources(files, resources);

    expect(result).toHaveLength(2);

    const dashboard = result.find((r) => r.path === 'new-dashboard-2025-10-24-NKAPX.json');
    expect(dashboard?.file).toBeDefined();
    expect(dashboard?.resource).toBeDefined();

    const folder = result.find((r) => r.path === 'unsynced-folder');
    expect(folder?.file).toBeUndefined();
    expect(folder?.resource).toBeDefined();
    expect(folder?.resource?.resource).toBe('folders');
  });
});

describe('getTreeItemKind', () => {
  it('should return the dashboard kind for dashboard resources', () => {
    const result = getTreeItemKind('dashboards/test.json', mockResource);

    expect(result).toBe(CORE_KINDS.dashboard);
  });

  it('should return the folder kind for folder resources', () => {
    const result = getTreeItemKind('dashboards', mockFolderResource);

    expect(result).toBe(CORE_KINDS.folder);
  });

  it('should return the playlist kind for playlist resources', () => {
    const result = getTreeItemKind('my-playlist.json', mockPlaylistResource);

    expect(result).toBe(CORE_KINDS.playlist);
  });

  it('should return the folder kind for a path without an extension or resource', () => {
    expect(getTreeItemKind('some/path', undefined)).toBe(CORE_KINDS.folder);
  });

  it('should return no kind for unsynced files regardless of extension', () => {
    expect(getTreeItemKind('some/path/file.json', undefined)).toBeUndefined();
    expect(getTreeItemKind('some/path/file.txt', undefined)).toBeUndefined();
  });

  it('should return no kind when resource type is unknown', () => {
    const unknownResource = {
      ...mockResource,
      resource: 'unknown-type',
    };

    const result = getTreeItemKind('some/path', unknownResource);

    expect(result).toBeUndefined();
  });

  it('should return no kind when the resource name belongs to another group', () => {
    const otherGroup = { ...mockResource, group: 'dashboardv2.example.app' };

    expect(getTreeItemKind('dashboards/test.json', otherGroup)).toBeUndefined();
  });
});

describe('getIconName', () => {
  it('should return the icon of the item kind', () => {
    expect(getIconName({ kind: CORE_KINDS.dashboard })).toBe('apps');
    expect(getIconName({ kind: CORE_KINDS.folder })).toBe('folder');
    expect(getIconName({ kind: CORE_KINDS.playlist })).toBe('presentation-play');
  });

  it('should fall back to the file icon for an item without a kind', () => {
    expect(getIconName({})).toBe('file-alt');
  });
});

describe('getTypeLabel', () => {
  it('should return the label of the kind, or File for an item without a kind', () => {
    expect(getTypeLabel({ kind: CORE_KINDS.librarypanel })).toBe('Library panel');
    expect(getTypeLabel({})).toBe('File');
  });
});

describe('getStatus', () => {
  it('should return synced when both hashes exist and match', () => {
    expect(getStatus('abc123', 'abc123')).toBe('synced');
  });

  it('should return pending when both hashes exist but differ', () => {
    expect(getStatus('abc123', 'xyz789')).toBe('pending');
  });

  it('should return pending when only file hash exists', () => {
    expect(getStatus('abc123', undefined)).toBe('pending');
  });

  it('should return pending when only resource hash exists', () => {
    expect(getStatus(undefined, 'abc123')).toBe('pending');
  });

  it('should return pending when neither hash exists', () => {
    expect(getStatus(undefined, undefined)).toBe('pending');
  });

  it('should return synced for inferred folder (empty file hash) with resource', () => {
    // Empty hash means folder was inferred from file paths
    expect(getStatus('', 'abc123')).toBe('synced');
  });

  it('should return pending for inferred folder (empty file hash) without resource', () => {
    expect(getStatus('', undefined)).toBe('pending');
  });
});

describe('buildTree', () => {
  it('should build tree with folder hierarchy', () => {
    const mergedItems = [
      { path: 'folder', file: { path: 'folder', hash: '' } },
      { path: 'folder/subfolder', file: { path: 'folder/subfolder', hash: '' } },
      { path: 'folder/subfolder/file.json', file: { path: 'folder/subfolder/file.json', size: '100', hash: 'h1' } },
    ];

    const result = buildTree(mergedItems);

    expect(result).toHaveLength(1);
    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].path).toBe('folder');
    expect(result[0].children).toHaveLength(1);
    expect(result[0].children[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].children[0].path).toBe('folder/subfolder');
  });

  it('should place files under correct parent folders', () => {
    const mergedItems = [
      { path: 'folder', file: { path: 'folder', hash: '' } },
      { path: 'folder/file.txt', file: { path: 'folder/file.txt', size: '100', hash: 'h1' } },
    ];

    const result = buildTree(mergedItems);

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('folder');
    expect(result[0].children).toHaveLength(1);
    expect(result[0].children[0].path).toBe('folder/file.txt');
    expect(result[0].children[0].kind).toBeUndefined();
  });

  it('should sort folders before files', () => {
    const mergedItems = [
      { path: 'file.txt', file: { path: 'file.txt', size: '100', hash: 'h1' } },
      { path: 'folder', file: { path: 'folder', hash: '' } },
      { path: 'folder/nested.txt', file: { path: 'folder/nested.txt', size: '100', hash: 'h2' } },
    ];

    const result = buildTree(mergedItems);

    expect(result).toHaveLength(2);
    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].title).toBe('folder');
    expect(result[1].kind).toBeUndefined();
    expect(result[1].title).toBe('file.txt');
  });

  it('should sort alphabetically within same type', () => {
    const mergedItems = [
      { path: 'zebra.json', file: { path: 'zebra.json', size: '100', hash: 'h1' } },
      { path: 'apple.json', file: { path: 'apple.json', size: '100', hash: 'h2' } },
      { path: 'mango.json', file: { path: 'mango.json', size: '100', hash: 'h3' } },
    ];

    const result = buildTree(mergedItems);

    expect(result).toHaveLength(3);
    expect(result[0].title).toBe('apple.json');
    expect(result[1].title).toBe('mango.json');
    expect(result[2].title).toBe('zebra.json');
  });

  it('should type a directory inferred from file paths as a folder even with a dot in its name', () => {
    const merged = mergeFilesAndResources([{ path: 'team.v2/dash.json', hash: 'h1' }], []);

    const result = buildTree(merged);

    expect(result[0].kind).toBe(CORE_KINDS.folder);
  });

  it('should treat a nested item as a root when its parent folder is absent', () => {
    // buildTree does not infer parent folders (mergeFilesAndResources does); given a nested
    // path whose parent is not in the merged set, the node falls back to a root.
    const mergedItems = [
      { path: 'orphans/dashboard.json', file: { path: 'orphans/dashboard.json', size: '100', hash: 'h1' } },
    ];

    const result = buildTree(mergedItems);

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('orphans/dashboard.json');
    expect(result[0].children).toHaveLength(0);
  });

  it('should handle root-level items', () => {
    const mergedItems = [{ path: 'root-file.txt', file: { path: 'root-file.txt', size: '100', hash: 'h1' } }];

    const result = buildTree(mergedItems);

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('root-file.txt');
    expect(result[0].kind).toBeUndefined();
  });

  describe('root folder', () => {
    const root = { path: '', resource: { ...mockFolderResource, path: '' } };

    it('should nest a top-level item under the root folder', () => {
      const result = buildTree([root, { path: 'a.json', file: { path: 'a.json', hash: 'h1' } }]);

      expect(result).toHaveLength(1);
      expect(result[0].children.map((child) => child.path)).toEqual(['a.json']);
    });

    it('should nest an item with an absent parent under the root folder', () => {
      const result = buildTree([root, { path: 'orphan/a.json', file: { path: 'orphan/a.json', hash: 'h1' } }]);

      expect(result).toHaveLength(1);
      expect(result[0].children.map((child) => child.path)).toEqual(['orphan/a.json']);
    });

    it('should mark the root folder synced without a file', () => {
      expect(buildTree([root])[0].status).toBe('synced');
    });

    it('should not flag the root folder for missing folder metadata', () => {
      expect(buildTree([root])[0].missingFolderMetadata).toBeUndefined();
    });
  });

  it('should handle deeply nested paths', () => {
    const mergedItems = [
      { path: 'a', file: { path: 'a', hash: '' } },
      { path: 'a/b', file: { path: 'a/b', hash: '' } },
      { path: 'a/b/c', file: { path: 'a/b/c', hash: '' } },
      { path: 'a/b/c/d', file: { path: 'a/b/c/d', hash: '' } },
      { path: 'a/b/c/d/e', file: { path: 'a/b/c/d/e', hash: '' } },
      { path: 'a/b/c/d/e/file.txt', file: { path: 'a/b/c/d/e/file.txt', size: '100', hash: 'h1' } },
    ];

    const result = buildTree(mergedItems);

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('a');

    // Traverse to the deepest file
    let current = result[0];
    const expectedPaths = ['a', 'a/b', 'a/b/c', 'a/b/c/d', 'a/b/c/d/e'];
    for (let i = 0; i < expectedPaths.length; i++) {
      expect(current.path).toBe(expectedPaths[i]);
      expect(current.kind).toBe(CORE_KINDS.folder);
      if (i < expectedPaths.length - 1) {
        current = current.children[0];
      }
    }

    // Check the file is in the last folder
    const lastFolder = current;
    expect(lastFolder.children).toHaveLength(1);
    expect(lastFolder.children[0].path).toBe('a/b/c/d/e/file.txt');
    expect(lastFolder.children[0].kind).toBeUndefined();
  });

  it('should handle empty input', () => {
    const result = buildTree([]);

    expect(result).toHaveLength(0);
  });

  it('should use resource info for folder nodes when available', () => {
    const mergedItems = [
      { path: 'dashboards', resource: mockFolderResource },
      { path: 'dashboards/test.json', resource: mockResource },
    ];

    const result = buildTree(mergedItems);

    expect(result).toHaveLength(1);
    expect(result[0].title).toBe('Dashboards Folder');
    expect(result[0].resourceName).toBe('folder-uid');
  });

  it('should set synced status when file and resource hashes match', () => {
    const mergedItems = [
      {
        path: 'dashboard.json',
        file: { path: 'dashboard.json', size: '100', hash: 'abc123def456' },
        resource: mockResource, // mockResource has hash: 'abc123def456'
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].status).toBe('synced');
  });

  it('should set pending status when file and resource hashes differ', () => {
    const mergedItems = [
      {
        path: 'dashboard.json',
        file: { path: 'dashboard.json', size: '100', hash: 'different-hash' },
        resource: mockResource,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].status).toBe('pending');
  });

  it('should not set status for non-JSON files', () => {
    const mergedItems = [{ path: 'file.txt', file: { path: 'file.txt', size: '100', hash: 'h1' } }];

    const result = buildTree(mergedItems);

    expect(result[0].status).toBeUndefined();
  });

  it('should show unsynced JSON files as File type with pending status', () => {
    const mergedItems = [{ path: 'dashboard.json', file: { path: 'dashboard.json', size: '100', hash: 'h1' } }];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBeUndefined();
    expect(result[0].status).toBe('pending');
  });

  it('should set pending status when only resource exists', () => {
    const mergedItems = [{ path: 'dashboard.json', resource: mockResource }];

    const result = buildTree(mergedItems);

    expect(result[0].status).toBe('pending');
  });

  it('should set synced status for a playlist when file and resource hashes match', () => {
    const mergedItems = [
      {
        path: 'my-playlist.json',
        file: { path: 'my-playlist.json', size: '100', hash: 'pl123' },
        resource: mockPlaylistResource, // mockPlaylistResource has hash: 'pl123'
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.playlist);
    expect(result[0].status).toBe('synced');
  });

  it('should set pending status for a playlist when file and resource hashes differ', () => {
    const mergedItems = [
      {
        path: 'my-playlist.json',
        file: { path: 'my-playlist.json', size: '100', hash: 'different-hash' },
        resource: mockPlaylistResource,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.playlist);
    expect(result[0].status).toBe('pending');
  });

  it('should set folder status to synced when all children are synced', () => {
    const syncedResource = { ...mockResource, hash: 'matching-hash' };
    const mergedItems = [
      { path: 'folder', file: { path: 'folder', hash: '' }, resource: mockFolderResource },
      {
        path: 'folder/_folder.json',
        file: { path: 'folder/_folder.json', size: '200', hash: mockFolderResource.hash },
      },
      {
        path: 'folder/dashboard1.json',
        file: { path: 'folder/dashboard1.json', size: '100', hash: 'matching-hash' },
        resource: syncedResource,
      },
      {
        path: 'folder/dashboard2.json',
        file: { path: 'folder/dashboard2.json', size: '100', hash: 'matching-hash' },
        resource: { ...syncedResource, name: 'other-uid' },
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].resourceName).toBe('folder-uid');
    expect(result[0].status).toBe('synced');
  });

  it('should set folder status to pending when any child is pending', () => {
    const syncedResource = { ...mockResource, hash: 'matching-hash' };
    const mergedItems = [
      { path: 'folder', resource: mockFolderResource },
      {
        path: 'folder/dashboard1.json',
        file: { path: 'folder/dashboard1.json', size: '100', hash: 'matching-hash' },
        resource: syncedResource,
      },
      {
        path: 'folder/dashboard2.json',
        file: { path: 'folder/dashboard2.json', size: '100', hash: 'different-hash' },
        resource: syncedResource,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].resourceName).toBe('folder-uid');
    expect(result[0].status).toBe('pending');
  });

  it('should propagate pending status from nested folders', () => {
    const syncedResource = { ...mockResource, hash: 'matching-hash' };
    const mergedItems = [
      { path: 'parent', file: { path: 'parent', hash: '' } },
      { path: 'parent/child', file: { path: 'parent/child', hash: '' } },
      {
        path: 'parent/child/dashboard.json',
        file: { path: 'parent/child/dashboard.json', size: '100', hash: 'different-hash' },
        resource: syncedResource,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].path).toBe('parent');
    expect(result[0].status).toBe('pending');
    expect(result[0].children[0].path).toBe('parent/child');
    expect(result[0].children[0].status).toBe('pending');
  });

  it('should set pending status for unsynced folders with no dashboard children', () => {
    const mergedItems = [
      {
        path: 'unsynced-folder',
        resource: {
          path: 'unsynced-folder',
          group: 'folder.grafana.app',
          resource: 'folders',
          name: 'unsynced-folder-pyqothnbi8kcxjvo7tnujum7',
          hash: '',
          title: 'unsynced-folder',
          folder: 'repository-89cac64',
        },
      },
      {
        path: 'new-dashboard-2025-10-24-NKAPX.json',
        file: {
          path: 'new-dashboard-2025-10-24-NKAPX.json',
          hash: '78383507641a9fe0c6dc715bf81989c2732e84df',
        },
        resource: {
          path: 'new-dashboard-2025-10-24-NKAPX.json',
          group: 'dashboard.grafana.app',
          resource: 'dashboards',
          name: 'dcf20b2odenyf4d',
          hash: '78383507641a9fe0c6dc715bf81989c2732e84df',
          title: 'v2 dashboard',
          folder: 'repository-89cac64',
        },
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].status).toBe('pending');
  });

  it('should set pending status for folder in resources but not in files', () => {
    // Folder only exists in resources (e.g., deleted from repo but not synced yet)
    const mergedItems = [
      { path: 'folder', resource: mockFolderResource },
      { path: 'folder/file.txt', file: { path: 'folder/file.txt', size: '100', hash: 'h1' } },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].resourceName).toBe('folder-uid');
    expect(result[0].status).toBe('pending');
  });

  it('should set synced status for folder inferred from files with matching resource', () => {
    // Folder inferred from file paths AND exists in resources with its metadata file
    // matching the resource hash → synced.
    const syncedResource = { ...mockResource, hash: 'matching-hash' };
    const mergedItems = [
      { path: 'folder', file: { path: 'folder', hash: '' }, resource: mockFolderResource },
      {
        path: 'folder/_folder.json',
        file: { path: 'folder/_folder.json', size: '200', hash: mockFolderResource.hash },
      },
      {
        path: 'folder/dashboard.json',
        file: { path: 'folder/dashboard.json', size: '100', hash: 'matching-hash' },
        resource: syncedResource,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].resourceName).toBe('folder-uid');
    expect(result[0].status).toBe('synced');
  });

  it('should set missingFolderMetadata to true for provisioned folder without _folder.json', () => {
    const mergedItems = [
      { path: 'dashboards', file: { path: 'dashboards', hash: '' }, resource: mockFolderResource },
      {
        path: 'dashboards/my-dashboard.json',
        file: { path: 'dashboards/my-dashboard.json', size: '100', hash: 'abc123def456' },
        resource: mockResource,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].missingFolderMetadata).toBe(true);
  });

  it('should set missingFolderMetadata to false for provisioned folder with _folder.json', () => {
    const mergedItems = [
      { path: 'dashboards', file: { path: 'dashboards', hash: '' }, resource: mockFolderResource },
      { path: 'dashboards/_folder.json', file: { path: 'dashboards/_folder.json', size: '200', hash: 'meta123' } },
      {
        path: 'dashboards/my-dashboard.json',
        file: { path: 'dashboards/my-dashboard.json', size: '100', hash: 'abc123def456' },
        resource: mockResource,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].missingFolderMetadata).toBe(false);
  });

  it('should hide _folder.json and point its folder at it', () => {
    const mergedItems = [
      { path: 'dashboards', file: { path: 'dashboards', hash: '' }, resource: mockFolderResource },
      { path: 'dashboards/_folder.json', file: { path: 'dashboards/_folder.json', size: '200', hash: 'meta123' } },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].children).toHaveLength(0);
    expect(result[0].metadataPath).toBe('dashboards/_folder.json');
  });

  it('should mark the folder synced when its hash matches the parent folder resource hash', () => {
    // The folder resource hash IS the synced metadata hash, so _folder.json is compared
    // against its parent folder's resource hash (not its own resource — it has none).
    const syncedDashboard = { ...mockResource, hash: 'matching-hash' };
    const mergedItems = [
      { path: 'dashboards', file: { path: 'dashboards', hash: '' }, resource: mockFolderResource },
      {
        path: 'dashboards/_folder.json',
        file: { path: 'dashboards/_folder.json', size: '200', hash: mockFolderResource.hash },
      },
      {
        path: 'dashboards/my-dashboard.json',
        file: { path: 'dashboards/my-dashboard.json', size: '100', hash: 'matching-hash' },
        resource: syncedDashboard,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].status).toBe('synced');
  });

  it('should mark parent folder pending when _folder.json was updated remotely', () => {
    // File hash differs from the folder resource hash → metadata file was updated in the
    // remote repo but not yet synced. The parent folder must reflect this.
    const syncedDashboard = { ...mockResource, hash: 'matching-hash' };
    const mergedItems = [
      { path: 'dashboards', file: { path: 'dashboards', hash: '' }, resource: mockFolderResource },
      {
        path: 'dashboards/_folder.json',
        file: { path: 'dashboards/_folder.json', size: '200', hash: 'updated-meta-hash' },
      },
      {
        path: 'dashboards/my-dashboard.json',
        file: { path: 'dashboards/my-dashboard.json', size: '100', hash: 'matching-hash' },
        resource: syncedDashboard,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].status).toBe('pending');
  });

  it('should mark parent folder pending when _folder.json was added but folder has no metadata hash yet', () => {
    // File present in repo but parent folder resource has empty hash → freshly added,
    // not yet reflected on the resource.
    const folderWithoutMetadataHash = { ...mockFolderResource, hash: '' };
    const syncedDashboard = { ...mockResource, hash: 'matching-hash' };
    const mergedItems = [
      { path: 'dashboards', file: { path: 'dashboards', hash: '' }, resource: folderWithoutMetadataHash },
      {
        path: 'dashboards/_folder.json',
        file: { path: 'dashboards/_folder.json', size: '200', hash: 'new-meta-hash' },
      },
      {
        path: 'dashboards/my-dashboard.json',
        file: { path: 'dashboards/my-dashboard.json', size: '100', hash: 'matching-hash' },
        resource: syncedDashboard,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].status).toBe('pending');
  });

  it('should mark parent folder pending when _folder.json was removed remotely but folder resource still has metadata hash', () => {
    // File missing from the remote repo but folder resource still has a non-empty hash →
    // metadata was previously synced and the file was deleted. The folder must reflect pending.
    const syncedDashboard = { ...mockResource, hash: 'matching-hash' };
    const mergedItems = [
      { path: 'dashboards', file: { path: 'dashboards', hash: '' }, resource: mockFolderResource },
      {
        path: 'dashboards/my-dashboard.json',
        file: { path: 'dashboards/my-dashboard.json', size: '100', hash: 'matching-hash' },
        resource: syncedDashboard,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].missingFolderMetadata).toBe(true);
    expect(result[0].status).toBe('pending');
  });

  it('should keep parent folder synced when _folder.json is missing and folder has no metadata hash (never had metadata)', () => {
    // Folder resource hash empty → never had metadata. Missing _folder.json is the
    // expected state; folder should not be flagged pending on this account.
    const folderWithoutMetadataHash = { ...mockFolderResource, hash: '' };
    const syncedDashboard = { ...mockResource, hash: 'matching-hash' };
    const mergedItems = [
      { path: 'dashboards', file: { path: 'dashboards', hash: '' }, resource: folderWithoutMetadataHash },
      {
        path: 'dashboards/my-dashboard.json',
        file: { path: 'dashboards/my-dashboard.json', size: '100', hash: 'matching-hash' },
        resource: syncedDashboard,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].missingFolderMetadata).toBe(true);
    expect(result[0].status).toBe('synced');
  });

  it('should mark inferred parent folder pending when parent has no resource', () => {
    // Matrix row 6: parent folder is inferred from file paths but not yet provisioned
    // (no resource), so getFolderMetadataResourceHash returns undefined → pending folder.
    const syncedDashboard = { ...mockResource, hash: 'matching-hash' };
    const mergedItems = [
      // Inferred folder (no resource) — same shape mergeFilesAndResources produces.
      { path: 'dashboards', file: { path: 'dashboards', hash: '' } },
      {
        path: 'dashboards/_folder.json',
        file: { path: 'dashboards/_folder.json', size: '200', hash: 'some-meta-hash' },
      },
      {
        path: 'dashboards/my-dashboard.json',
        file: { path: 'dashboards/my-dashboard.json', size: '100', hash: 'matching-hash' },
        resource: syncedDashboard,
      },
    ];

    const result = buildTree(mergedItems);

    const folder = result.find((n) => n.path === 'dashboards');
    expect(folder?.kind).toBe(CORE_KINDS.folder);
    expect(folder?.resourceName).toBeUndefined();
    expect(folder?.status).toBe('pending');
  });

  it('should mark folder pending when _folder.json is synced but a sibling dashboard is pending', () => {
    // Matrix row 9: a synced metadata file does not save the parent folder when another
    // child (a dashboard) is out of sync — the dashboard's pending status propagates.
    const driftedDashboard = { ...mockResource, hash: 'resource-hash' };
    const mergedItems = [
      { path: 'dashboards', file: { path: 'dashboards', hash: '' }, resource: mockFolderResource },
      {
        path: 'dashboards/_folder.json',
        file: { path: 'dashboards/_folder.json', size: '200', hash: mockFolderResource.hash },
      },
      {
        path: 'dashboards/my-dashboard.json',
        file: { path: 'dashboards/my-dashboard.json', size: '100', hash: 'file-hash-drifted' },
        resource: driftedDashboard,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].status).toBe('pending');
    const dashboardNode = result[0].children.find((c) => c.path === 'dashboards/my-dashboard.json');
    expect(dashboardNode?.status).toBe('pending');
  });

  it('should evaluate sibling folders independently when one has pending metadata and the other is fully synced', () => {
    // Matrix row 12: a pending _folder.json in one folder must not bleed into a sibling
    // folder that is fully synced.
    const folderASynced: ResourceListItem = {
      ...mockFolderResource,
      path: 'folder-a',
      name: 'folder-a-uid',
      hash: 'meta-a',
    };
    const folderBSynced: ResourceListItem = {
      ...mockFolderResource,
      path: 'folder-b',
      name: 'folder-b-uid',
      hash: 'meta-b',
    };
    const dashboardA = { ...mockResource, name: 'dash-a', hash: 'dash-a-hash' };
    const dashboardB = { ...mockResource, name: 'dash-b', hash: 'dash-b-hash' };
    const mergedItems = [
      { path: 'folder-a', file: { path: 'folder-a', hash: '' }, resource: folderASynced },
      // folder-a metadata is updated remotely (file hash differs from resource hash) → pending
      {
        path: 'folder-a/_folder.json',
        file: { path: 'folder-a/_folder.json', size: '200', hash: 'meta-a-drifted' },
      },
      {
        path: 'folder-a/dashboard.json',
        file: { path: 'folder-a/dashboard.json', size: '100', hash: 'dash-a-hash' },
        resource: dashboardA,
      },
      // folder-b is fully synced (metadata file hash matches resource hash)
      { path: 'folder-b', file: { path: 'folder-b', hash: '' }, resource: folderBSynced },
      {
        path: 'folder-b/_folder.json',
        file: { path: 'folder-b/_folder.json', size: '200', hash: folderBSynced.hash },
      },
      {
        path: 'folder-b/dashboard.json',
        file: { path: 'folder-b/dashboard.json', size: '100', hash: 'dash-b-hash' },
        resource: dashboardB,
      },
    ];

    const result = buildTree(mergedItems);

    const folderA = result.find((n) => n.path === 'folder-a');
    const folderB = result.find((n) => n.path === 'folder-b');
    expect(folderA?.status).toBe('pending');
    expect(folderB?.status).toBe('synced');
  });

  it('should ignore root-level _folder.json (no parent resource)', () => {
    const mergedItems = [{ path: '_folder.json', file: { path: '_folder.json', size: '200', hash: 'meta-root' } }];

    expect(buildTree(mergedItems)).toEqual([]);
  });

  it('should not set missingFolderMetadata for inferred folders without a resource', () => {
    const mergedItems = [
      { path: 'dashboards', file: { path: 'dashboards', hash: '' } },
      {
        path: 'dashboards/my-dashboard.json',
        file: { path: 'dashboards/my-dashboard.json', size: '100', hash: 'abc123def456' },
        resource: mockResource,
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].missingFolderMetadata).toBeUndefined();
  });

  it('should set missingFolderMetadata for root-level provisioned folder', () => {
    const rootFolderResource: ResourceListItem = {
      ...mockFolderResource,
      path: 'root-folder',
    };
    const mergedItems = [
      { path: 'root-folder', resource: rootFolderResource },
      { path: 'root-folder/file.json', file: { path: 'root-folder/file.json', size: '100', hash: 'h1' } },
    ];

    const result = buildTree(mergedItems);

    const folder = result.find((n) => n.path === 'root-folder');
    expect(folder?.kind).toBe(CORE_KINDS.folder);
    expect(folder?.missingFolderMetadata).toBe(true);
  });

  it('should handle nested folders with mixed metadata presence', () => {
    const parentFolderResource: ResourceListItem = {
      ...mockFolderResource,
      path: 'parent',
      name: 'parent-uid',
      title: 'Parent',
    };
    const childFolderResource: ResourceListItem = {
      ...mockFolderResource,
      path: 'parent/child',
      name: 'child-uid',
      title: 'Child',
    };
    const mergedItems = [
      { path: 'parent', file: { path: 'parent', hash: '' }, resource: parentFolderResource },
      { path: 'parent/_folder.json', file: { path: 'parent/_folder.json', size: '100', hash: 'meta1' } },
      { path: 'parent/child', file: { path: 'parent/child', hash: '' }, resource: childFolderResource },
      // No parent/child/_folder.json — child is missing metadata
      {
        path: 'parent/child/dashboard.json',
        file: { path: 'parent/child/dashboard.json', size: '100', hash: 'h1' },
        resource: { ...mockResource, path: 'parent/child/dashboard.json', hash: 'h1' },
      },
    ];

    const result = buildTree(mergedItems);

    expect(result[0].path).toBe('parent');
    expect(result[0].missingFolderMetadata).toBe(false);

    const child = result[0].children.find((n) => n.path === 'parent/child');
    expect(child?.missingFolderMetadata).toBe(true);
  });
});

describe('flattenTree', () => {
  it('should flatten nested tree structure', () => {
    const tree: TreeItem[] = [
      {
        path: 'folder',
        title: 'Folder',
        kind: CORE_KINDS.folder,
        level: 0,
        children: [
          {
            path: 'folder/file.json',
            title: 'file.json',
            level: 0,
            children: [],
          },
        ],
      },
    ];

    const result = flattenTree(tree);

    expect(result).toHaveLength(2);
    expect(result[0].item.path).toBe('folder');
    expect(result[1].item.path).toBe('folder/file.json');
  });

  it('should set correct level for each item', () => {
    const tree: TreeItem[] = [
      {
        path: 'folder',
        title: 'Folder',
        kind: CORE_KINDS.folder,
        level: 0,
        children: [
          {
            path: 'folder/subfolder',
            title: 'Subfolder',
            kind: CORE_KINDS.folder,
            level: 0,
            children: [
              {
                path: 'folder/subfolder/file.json',
                title: 'file.json',
                level: 0,
                children: [],
              },
            ],
          },
        ],
      },
    ];

    const result = flattenTree(tree);

    expect(result).toHaveLength(3);
    expect(result[0].level).toBe(0);
    expect(result[1].level).toBe(1);
    expect(result[2].level).toBe(2);
  });

  it('should include all children', () => {
    const tree: TreeItem[] = [
      {
        path: 'folder',
        title: 'Folder',
        kind: CORE_KINDS.folder,
        level: 0,
        children: [
          { path: 'folder/a.json', title: 'a.json', level: 0, children: [] },
          { path: 'folder/b.json', title: 'b.json', level: 0, children: [] },
          { path: 'folder/c.json', title: 'c.json', level: 0, children: [] },
        ],
      },
    ];

    const result = flattenTree(tree);

    expect(result).toHaveLength(4);
  });

  it('should handle empty tree', () => {
    const result = flattenTree([]);

    expect(result).toHaveLength(0);
  });

  it('should mark folders expandable and expand everything when no expanded set is given', () => {
    const tree: TreeItem[] = [
      {
        path: 'folder',
        title: 'Folder',
        kind: CORE_KINDS.folder,
        level: 0,
        children: [{ path: 'folder/file.json', title: 'file.json', level: 0, children: [] }],
      },
    ];

    const result = flattenTree(tree);

    expect(result).toHaveLength(2);
    expect(result[0].isExpandable).toBe(true);
    expect(result[0].isExpanded).toBe(true);
    expect(result[1].isExpandable).toBe(false);
    expect(result[1].isExpanded).toBe(false);
  });

  it('should hide children of folders that are not in the expanded set', () => {
    const tree: TreeItem[] = [
      {
        path: 'folder',
        title: 'Folder',
        kind: CORE_KINDS.folder,
        level: 0,
        children: [{ path: 'folder/file.json', title: 'file.json', level: 0, children: [] }],
      },
    ];

    const result = flattenTree(tree, new Set());

    expect(result).toHaveLength(1);
    expect(result[0].item.path).toBe('folder');
    expect(result[0].isExpandable).toBe(true);
    expect(result[0].isExpanded).toBe(false);
  });

  it('should show children only for expanded folders', () => {
    const tree: TreeItem[] = [
      {
        path: 'folder',
        title: 'Folder',
        kind: CORE_KINDS.folder,
        level: 0,
        children: [
          {
            path: 'folder/subfolder',
            title: 'Subfolder',
            kind: CORE_KINDS.folder,
            level: 0,
            children: [{ path: 'folder/subfolder/file.json', title: 'file.json', level: 0, children: [] }],
          },
        ],
      },
    ];

    // Only the top folder is expanded, so its child folder shows but the grandchild file stays hidden.
    const result = flattenTree(tree, new Set(['folder']));

    expect(result).toHaveLength(2);
    expect(result[0].item.path).toBe('folder');
    expect(result[0].isExpanded).toBe(true);
    expect(result[1].item.path).toBe('folder/subfolder');
    expect(result[1].isExpanded).toBe(false);
  });
});

describe('filterTree', () => {
  const sampleTree: TreeItem[] = [
    {
      path: 'dashboards',
      title: 'Dashboards',
      kind: CORE_KINDS.folder,
      level: 0,
      children: [
        {
          path: 'dashboards/monitoring.json',
          title: 'System Monitoring',
          kind: CORE_KINDS.dashboard,
          level: 0,
          children: [],
        },
        {
          path: 'dashboards/sales.json',
          title: 'Sales Report',
          kind: CORE_KINDS.dashboard,
          level: 0,
          children: [],
        },
      ],
    },
    {
      path: 'config.json',
      title: 'config.json',
      level: 0,
      children: [],
    },
  ];

  it('should return all items when query is empty', () => {
    const result = filterTree(sampleTree, '');

    expect(result).toEqual(sampleTree);
  });

  it('should filter by path (case-insensitive)', () => {
    const result = filterTree(sampleTree, 'MONITORING');

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('dashboards');
    expect(result[0].children).toHaveLength(1);
    expect(result[0].children[0].path).toBe('dashboards/monitoring.json');
  });

  it('should filter by title (case-insensitive)', () => {
    const result = filterTree(sampleTree, 'sales report');

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('dashboards');
    expect(result[0].children).toHaveLength(1);
    expect(result[0].children[0].title).toBe('Sales Report');
  });

  it('should include parent folders when child matches', () => {
    const result = filterTree(sampleTree, 'monitoring');

    expect(result).toHaveLength(1);
    expect(result[0].kind).toBe(CORE_KINDS.folder);
    expect(result[0].path).toBe('dashboards');
    expect(result[0].children).toHaveLength(1);
  });

  it('should return empty array when nothing matches', () => {
    const result = filterTree(sampleTree, 'nonexistent');

    expect(result).toHaveLength(0);
  });

  it('should match folder itself if query matches folder name', () => {
    const result = filterTree(sampleTree, 'dashboards');

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('dashboards');
    // When folder matches, all children are included
    expect(result[0].children).toHaveLength(2);
  });

  it('should match root level items', () => {
    const result = filterTree(sampleTree, 'config');

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('config.json');
  });
});

describe('getStatusCategory', () => {
  const item = (overrides: Partial<TreeItem>): TreeItem => ({
    path: 'a.json',
    title: 'a',
    kind: CORE_KINDS.dashboard,
    level: 0,
    children: [],
    ...overrides,
  });

  it('should return the sync status when there is no warning', () => {
    expect(getStatusCategory(item({ status: 'synced' }))).toBe('synced');
    expect(getStatusCategory(item({ status: 'pending' }))).toBe('pending');
  });

  it('should return undefined when there is no status', () => {
    expect(getStatusCategory(item({ status: undefined }))).toBeUndefined();
  });

  it('should return warning when folder metadata is missing', () => {
    expect(getStatusCategory(item({ status: 'pending', missingFolderMetadata: true }))).toBe('warning');
  });
});

describe('filterByStatusAndResources by status', () => {
  const sampleTree: TreeItem[] = [
    {
      path: 'dashboards',
      title: 'Dashboards',
      kind: CORE_KINDS.folder,
      level: 0,
      status: 'pending',
      children: [
        {
          path: 'dashboards/monitoring.json',
          title: 'System Monitoring',
          kind: CORE_KINDS.dashboard,
          level: 0,
          status: 'synced',
          children: [],
        },
        {
          path: 'dashboards/sales.json',
          title: 'Sales Report',
          kind: CORE_KINDS.dashboard,
          level: 0,
          status: 'pending',
          children: [],
        },
      ],
    },
    {
      path: 'reports',
      title: 'Reports',
      kind: CORE_KINDS.folder,
      level: 0,
      status: 'synced',
      children: [
        {
          path: 'reports/weekly.json',
          title: 'Weekly',
          kind: CORE_KINDS.dashboard,
          level: 0,
          status: 'synced',
          children: [],
        },
      ],
    },
  ];

  it('should return all items when no filter is selected', () => {
    expect(filterByStatusAndResources(sampleTree, [], [])).toEqual(sampleTree);
  });

  it('should keep only pending items and their ancestor folders', () => {
    const result = filterByStatusAndResources(sampleTree, ['pending'], []);

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('dashboards');
    expect(result[0].children).toHaveLength(1);
    expect(result[0].children[0].path).toBe('dashboards/sales.json');
  });

  it('should keep only synced items and their ancestor folders', () => {
    const result = filterByStatusAndResources(sampleTree, ['synced'], []);

    // Both folders have a synced descendant, and the synced 'reports' folder matches itself too.
    expect(result).toHaveLength(2);
    expect(result[0].path).toBe('dashboards');
    expect(result[0].children).toHaveLength(1);
    expect(result[0].children[0].path).toBe('dashboards/monitoring.json');
    expect(result[1].path).toBe('reports');
  });

  it('should combine multiple categories', () => {
    const result = filterByStatusAndResources(sampleTree, ['synced', 'pending'], []);

    expect(result).toHaveLength(2);
    expect(result[0].children).toHaveLength(2);
  });

  it('should keep a folder that matches itself even without matching children', () => {
    const tree: TreeItem[] = [
      {
        path: 'folder',
        title: 'Folder',
        kind: CORE_KINDS.folder,
        level: 0,
        status: 'pending',
        children: [
          { path: 'folder/a.json', title: 'a', kind: CORE_KINDS.dashboard, level: 0, status: 'synced', children: [] },
        ],
      },
    ];

    const result = filterByStatusAndResources(tree, ['pending'], []);

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('folder');
    expect(result[0].children).toHaveLength(0);
  });

  it('should match the warning category when folder metadata is missing', () => {
    const tree: TreeItem[] = [
      {
        path: 'folder',
        title: 'Folder',
        kind: CORE_KINDS.folder,
        level: 0,
        status: 'pending',
        missingFolderMetadata: true,
        children: [],
      },
    ];

    expect(filterByStatusAndResources(tree, ['warning'], [])).toHaveLength(1);
  });
});

describe('filterByStatusAndResources by resource', () => {
  const tree: TreeItem[] = [
    {
      path: 'folder',
      title: 'Folder',
      kind: CORE_KINDS.folder,
      group: 'folder.grafana.app',
      resource: 'folders',
      level: 0,
      children: [
        {
          path: 'folder/a.json',
          title: 'a',
          kind: CORE_KINDS.dashboard,
          group: 'dashboard.grafana.app',
          resource: 'dashboards',
          level: 0,
          children: [],
        },
        {
          path: 'folder/b.json',
          title: 'b',
          group: 'example.grafana.app',
          resource: 'widgets',
          level: 0,
          children: [],
        },
        {
          path: 'folder/d.json',
          title: 'd',
          group: 'example.ext.grafana.app',
          resource: 'dashboards',
          level: 0,
          children: [],
        },
      ],
    },
    { path: 'c.json', title: 'c', level: 0, children: [] },
  ];

  it('should keep matching items and their ancestor folders, including kinds outside the registry', () => {
    const result = filterByStatusAndResources(tree, [], ['example.grafana.app/widgets']);

    expect(result).toHaveLength(1);
    expect(result[0].path).toBe('folder');
    expect(result[0].children.map((child) => child.path)).toEqual(['folder/b.json']);
  });

  it('should keep a folder that matches itself without its non-matching children', () => {
    const result = filterByStatusAndResources(tree, [], ['folder.grafana.app/folders']);

    expect(result).toHaveLength(1);
    expect(result[0].children).toHaveLength(0);
  });

  it('should tell apart kinds that share a plural in different groups', () => {
    const result = filterByStatusAndResources(tree, [], ['example.ext.grafana.app/dashboards']);

    expect(result[0].children.map((child) => child.path)).toEqual(['folder/d.json']);
  });

  it('should key the legacy folders group by the folder group', () => {
    expect(getResourceFilterKey('folders', 'folders')).toBe('folder.grafana.app/folders');
  });

  it('should match every member group of a collection kind by its collection group', () => {
    const dataSources: TreeItem[] = [
      {
        path: 'prom.json',
        title: 'prom',
        group: 'prometheus.datasource.grafana.app',
        resource: 'datasources',
        level: 0,
        children: [],
      },
      {
        path: 'loki.json',
        title: 'loki',
        group: 'loki.datasource.grafana.app',
        resource: 'datasources',
        level: 0,
        children: [],
      },
    ];
    const key = getResourceFilterKey('prometheus.datasource.grafana.app', 'datasources');

    expect(key).toBe('datasource.grafana.app/datasources');
    expect(filterByStatusAndResources(dataSources, [], [key]).map((item) => item.path)).toEqual([
      'prom.json',
      'loki.json',
    ]);
  });
});

describe('filterByStatusAndResources by status and resource', () => {
  const tree: TreeItem[] = [
    {
      path: 'folder',
      title: 'Folder',
      kind: CORE_KINDS.folder,
      group: 'folder.grafana.app',
      resource: 'folders',
      status: 'pending',
      level: 0,
      children: [
        {
          path: 'folder/a.json',
          title: 'a',
          kind: CORE_KINDS.dashboard,
          group: 'dashboard.grafana.app',
          resource: 'dashboards',
          status: 'synced',
          level: 0,
          children: [],
        },
      ],
    },
  ];

  it('should drop an ancestor folder when no item matches both filters', () => {
    expect(filterByStatusAndResources(tree, ['synced'], ['folder.grafana.app/folders'])).toEqual([]);
  });

  it('should keep an ancestor folder for a descendant that matches both filters', () => {
    const result = filterByStatusAndResources(tree, ['synced'], ['dashboard.grafana.app/dashboards']);

    expect(result).toHaveLength(1);
    expect(result[0].children.map((child) => child.path)).toEqual(['folder/a.json']);
  });
});
