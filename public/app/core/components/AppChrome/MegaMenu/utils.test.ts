import { cloneDeep } from 'lodash';

import { type NavModelItem } from '@grafana/data';
import { config, reportInteraction } from '@grafana/runtime';
import { type StarredNavItem } from 'app/core/navtree/constants';
import { ContextSrv, setContextSrv } from 'app/core/services/context_srv';

import {
  getEnrichedHelpItem,
  getActiveItem,
  removeHiddenItems,
  removeEmptySavedSections,
  enrichWithInteractionTracking,
} from './utils';

const starredDashboardUid = 'foo';
const mockNavTree: NavModelItem[] = [
  {
    text: 'Bookmarks',
    url: '/bookmarks',
    id: 'bookmarks',
    children: [
      {
        text: 'Item with children',
        url: '/itemWithChildren',
        id: 'item-with-children',
        parentItem: {
          text: 'Bookmarks',
          id: 'bookmarks',
        },
      },
    ],
  },
  {
    text: 'Item',
    url: '/item',
    id: 'item',
  },
  {
    text: 'Item with children',
    url: '/itemWithChildren',
    id: 'item-with-children',
    children: [
      {
        text: 'Child',
        url: '/child',
        id: 'child',
      },
    ],
  },
  {
    text: 'Base',
    url: '/',
    id: 'home',
  },
  {
    text: 'Starred',
    url: '/dashboards?starred',
    id: 'starred',
    children: [
      {
        id: `starred/${starredDashboardUid}`,
        text: 'Lazy Loading',
        url: `/d/${starredDashboardUid}/some-name`,
      },
    ],
  },
  {
    text: 'Dashboards',
    url: '/dashboards',
    id: 'dashboards',
  },
];

jest.mock('../../../app_events', () => ({
  publish: jest.fn(),
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
}));

describe('enrichConfigItems', () => {
  let mockHelpNode: NavModelItem = {
    id: 'help',
    text: 'Help',
  };
  let originalBuildInfo = { ...config.buildInfo };

  beforeAll(() => {
    config.buildInfo.versionString = '9.0.0-test';
  });

  afterAll(() => {
    config.buildInfo = originalBuildInfo;
  });

  it('enhances the help node with extra child links', () => {
    const contextSrv = new ContextSrv();
    setContextSrv(contextSrv);
    const helpNode = getEnrichedHelpItem(mockHelpNode);
    expect(helpNode.children).toContainEqual(
      expect.objectContaining({
        text: 'Documentation',
      })
    );
    expect(helpNode.children).toContainEqual(
      expect.objectContaining({
        text: 'Support',
      })
    );
    expect(helpNode.children).toContainEqual(
      expect.objectContaining({
        text: 'Community',
      })
    );
    expect(helpNode.children).toContainEqual(
      expect.objectContaining({
        text: 'Keyboard shortcuts',
      })
    );
  });

  it('adds the version string as subtitle', () => {
    const helpNode = getEnrichedHelpItem(mockHelpNode);
    expect(helpNode.subTitle).toBe(config.buildInfo.versionString);
  });

  it("doesn't mutate the original help node", () => {
    const originalHelpNode = cloneDeep(mockHelpNode);
    const newHelpNode = getEnrichedHelpItem(mockHelpNode);

    // The mockHelpNode should remain deeply equal to the clone we made of it
    expect(mockHelpNode).toEqual(originalHelpNode);

    // The new node should have a different identity than the original
    expect(newHelpNode).not.toBe(mockHelpNode);
    expect(newHelpNode.children).not.toBe(mockHelpNode.children);
  });
});

describe('enrichWithInteractionTracking', () => {
  beforeEach(() => {
    jest.mocked(reportInteraction).mockClear();
  });

  it('reports the kind a starred leaf carries', () => {
    const item: StarredNavItem = {
      text: 'Thing 1',
      id: 'starred/t1',
      url: '/a/test-things-app/things/t1',
      starredKind: 'things.ext.grafana.app/Thing',
    };

    enrichWithInteractionTracking(item, false).onClick?.();

    expect(reportInteraction).toHaveBeenCalledWith(
      'grafana_navigation_item_clicked',
      expect.objectContaining({ itemIsStarred: true, itemKind: 'things.ext.grafana.app/Thing' })
    );
  });

  it('reports non-starred items as not starred and without a kind', () => {
    const item: NavModelItem = {
      text: 'Playlists',
      id: 'dashboards/playlists',
      url: '/playlists',
      parentItem: { text: 'Dashboards', id: 'dashboards' },
    };

    enrichWithInteractionTracking(item, false).onClick?.();

    expect(reportInteraction).toHaveBeenCalledWith(
      'grafana_navigation_item_clicked',
      expect.objectContaining({ itemIsStarred: false, itemKind: undefined })
    );
  });
});

describe('getActiveItem', () => {
  it('returns an exact match at the top level', () => {
    const mockPage: NavModelItem = {
      text: 'Some current page',
      id: 'item',
    };
    expect(getActiveItem(mockNavTree, mockPage)?.id).toEqual('item');
  });

  it('returns parent item if no other matches in nav tree', () => {
    const mockPage: NavModelItem = {
      text: 'Some child page',
      id: 'something-that-doesnt-exist',
      parentItem: {
        text: 'Some home page',
        id: 'home',
      },
    };
    expect(getActiveItem(mockNavTree, mockPage)?.id).toEqual('home');
  });

  it('returns an exact child match', () => {
    const mockPage: NavModelItem = {
      text: 'Some child page',
      id: 'child',
      parentItem: {
        text: 'Item with children',
        id: 'item-with-children',
      },
    };
    expect(getActiveItem(mockNavTree, mockPage)?.id).toEqual('child');
  });

  it('handles home page', () => {
    const mockPage: NavModelItem = {
      text: 'Something else',
      id: 'not-home',
    };
    expect(getActiveItem(mockNavTree, mockPage, '/')?.id).toEqual('home');
  });
});

describe('hiding helpers', () => {
  const tree: NavModelItem[] = [
    { text: 'Home', id: 'home', url: '/' },
    { text: 'Explore', id: 'explore', url: '/explore' },
    {
      text: 'Dashboards',
      id: 'dashboards',
      url: '/dashboards',
      children: [
        { text: 'New', id: 'dashboards/new', url: '/dashboard/new', isCreateAction: true },
        { text: 'Playlists', id: 'dashboards/playlists', url: '/playlists' },
        { text: 'Snapshots', id: 'dashboards/snapshots', url: '/snapshots' },
      ],
    },
    {
      text: 'Administration',
      id: 'cfg',
      url: '/admin',
      children: [
        {
          text: 'Users & access',
          id: 'cfg/access',
          url: '/admin/access',
          children: [
            { text: 'Users', id: 'cfg/access/users', url: '/admin/users' },
            { text: 'Teams', id: 'cfg/access/teams', url: '/admin/teams' },
          ],
        },
        { text: 'Settings', id: 'cfg/settings', url: '/admin/settings' },
      ],
    },
  ];

  describe('removeHiddenItems (recursive)', () => {
    it('drops a hidden top-level section with its subtree', () => {
      expect(removeHiddenItems(tree, new Set(['dashboards'])).map((i) => i.id)).toEqual(['home', 'explore', 'cfg']);
    });

    it('drops a hidden child while keeping its non-hidden siblings and parent', () => {
      const result = removeHiddenItems(tree, new Set(['dashboards/playlists']));
      expect(result.map((i) => i.id)).toEqual(['home', 'explore', 'dashboards', 'cfg']);
      expect(result.find((i) => i.id === 'dashboards')?.children?.map((c) => c.id)).toEqual([
        'dashboards/new',
        'dashboards/snapshots',
      ]);
    });

    it('drops a deeply-nested child', () => {
      const result = removeHiddenItems(tree, new Set(['cfg/access/users']));
      const access = result.find((i) => i.id === 'cfg')?.children?.find((c) => c.id === 'cfg/access');
      expect(access?.children?.map((c) => c.id)).toEqual(['cfg/access/teams']);
    });
  });
});

describe('removeEmptySavedSections', () => {
  const items: NavModelItem[] = [
    { text: 'Home', id: 'home', url: '/' },
    { text: 'Starred', id: 'starred', url: '/dashboards?starred', children: [] },
    { text: 'Bookmarks', id: 'bookmarks', url: '/bookmarks' },
  ];
  const ids = (result: NavModelItem[]) => result.map((item) => item.id);

  it('drops empty Starred and Bookmarks sections once loaded', () => {
    expect(ids(removeEmptySavedSections(items, { starredPending: false, bookmarksPending: false }))).toEqual(['home']);
  });

  it('keeps pending sections so their loading/error state shows', () => {
    expect(ids(removeEmptySavedSections(items, { starredPending: true, bookmarksPending: true }))).toEqual([
      'home',
      'starred',
      'bookmarks',
    ]);
  });

  it('keeps sections that have children', () => {
    const withChildren = items.map((item) =>
      item.id === 'home' ? item : { ...item, children: [{ text: 'Child', url: '/child' }] }
    );
    expect(ids(removeEmptySavedSections(withChildren, { starredPending: false, bookmarksPending: false }))).toEqual([
      'home',
      'starred',
      'bookmarks',
    ]);
  });
});
