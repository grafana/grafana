import { HttpResponse } from 'msw';
import { type JSX, useEffect, useState } from 'react';
import { testWithAppKind } from 'test/helpers/testWithAppKind';
import { testWithStarsUser } from 'test/helpers/testWithStarsUser';
import { act, fireEvent, render, screen, userEvent, waitFor, within } from 'test/test-utils';

import { type NavModelItem, PluginExtensionPoints } from '@grafana/data';
import { config, reportExperimentView, reportInteraction, setBackendSrv, setPluginComponentsHook } from '@grafana/runtime';
import { getAppKindHandlers } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import {
  customGetUserPreferencesHandler,
  customPatchUserPreferencesHandler,
  getFolderFixtures,
  MOCK_APP_KIND,
  mockUserPreferences,
  setMockStarred,
  setMockStarredDashboards,
  setMockStarredFolders,
  setMockUserPreferences,
  setTestFlags,
} from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { createComponentWithMeta } from 'app/features/plugins/extensions/usePluginComponents';
import { getGrafanaSearcher } from 'app/features/search/service/searcher';

import { AppChromeService } from '../AppChromeService';

import { MegaMenu } from './MegaMenu';
import { type MegaMenuSectionProps } from './MegaMenuSectionExtensionPoint';
import { customisableNavTree, nestedNavTree } from './__mocks__/fixtures';
import {
  MEGA_MENU_NAV_HEIGHT_STORAGE_KEY,
  MEGA_MENU_SECTION_COLLAPSED_STORAGE_KEY,
} from './useMegaMenuSectionSplitter';
import { HIDDEN_NAV_ITEMS } from './utils';

jest.mock('../OrganizationSwitcher/OrganizationSwitcher', () => ({ OrganizationSwitcher: () => null }));
// The menu's own action comes from the Cloud setup guide; a stand-in shows where the menu puts it.
let mockMenuAction = false;
jest.mock('./MegaMenuExtensionPoint', () => ({
  MegaMenuExtensionPoint: () =>
    mockMenuAction ? jest.requireActual('react').createElement('button', { type: 'button' }, 'Pro plan') : null,
}));

jest.mock('app/features/search/service/searcher');
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
  reportExperimentView: jest.fn(),
}));

const [, { dashbdE, folderB }] = getFolderFixtures();
const STARRED_DASHBOARD = {
  uid: dashbdE.item.uid,
  name: dashbdE.item.title,
  url: `/d/${dashbdE.item.uid}`,
  kind: 'dashboard',
};
const setupSearcher = (items = [STARRED_DASHBOARD]) => {
  const search = jest.fn(({ name }: { name: string[] }) => {
    const rows = items.filter((d) => name.includes(d.uid));
    return Promise.resolve({ view: { length: rows.length, get: (i: number) => rows[i], toArray: () => rows } });
  });
  jest.mocked(getGrafanaSearcher).mockReturnValue({ search } as unknown as ReturnType<typeof getGrafanaSearcher>);
};

setBackendSrv(backendSrv);
setupMockServer();
const IA_FLAG = 'grafana.navigationInfoArchRefresh';
const OLD_FLAG = 'grafana.customizableMegaMenu';
const HIDDEN_KEY = 'grafana.navigation.megamenu.hidden-items';
const ORDER_KEY = 'grafana.navigation.megamenu.section-order';

const renderMegaMenu = ({
  navBarTree = customisableNavTree,
  bookmarkUrls = [],
  onClose = jest.fn(),
  chrome,
}: {
  navBarTree?: NavModelItem[];
  bookmarkUrls?: string[];
  onClose?: () => void;
  chrome?: AppChromeService;
} = {}) => {
  setMockUserPreferences({ navbar: { bookmarkUrls } });
  return render(<MegaMenu onClose={onClose} />, {
    preloadedState: { navBarTree },
    ...(chrome ? { grafanaContext: { chrome } } : {}),
  });
};

testWithStarsUser();
testWithAppKind();

// jsdom does not apply :hover styles; identify the control by its accessible label before hovering.
const pinControl = (label: string) => screen.getByLabelText(label);
const pinnedRegion = () => within(screen.getByRole('list', { name: 'Pinned items' }));

describe('MegaMenu', () => {
  beforeEach(() => {
    contextSrv.isSignedIn = true;
    contextSrv.user.isSignedIn = true;
    setTestFlags({ [IA_FLAG]: true });
    setMockStarredDashboards([STARRED_DASHBOARD.uid]);
    setupSearcher();
  });

  afterEach(async () => {
    window.localStorage.clear();
    await act(async () => setTestFlags({}));
    contextSrv.isSignedIn = false;
    contextSrv.user.isSignedIn = false;
    jest.clearAllMocks();
  });

  it('expands nested navigation while omitting Home and profile', async () => {
    const { user } = renderMegaMenu({ navBarTree: nestedNavTree });
    await user.click(await screen.findByRole('button', { name: 'Expand section: Section name' }));
    await user.click(screen.getByRole('button', { name: 'Expand section: Child1' }));
    expect(screen.getByRole('link', { name: 'Grandchild1' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Child2' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Home' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Profile' })).not.toBeInTheDocument();
  });

  it('shows a loading skeleton until preferences have loaded', async () => {
    server.use(customGetUserPreferencesHandler(() => new Promise(() => {})));
    renderMegaMenu();
    expect(await screen.findByRole('list', { name: 'Navigation' })).toHaveAttribute('aria-busy', 'true');
    expect(screen.queryByLabelText('Pin Explore')).not.toBeInTheDocument();
  });

  it.each([false, true])('uses IA presentation independently of the old flag (%s)', async (oldFlag) => {
    setTestFlags({ [IA_FLAG]: true, [OLD_FLAG]: oldFlag });
    const { user } = renderMegaMenu({ bookmarkUrls: ['/explore'] });
    expect(await screen.findByRole('list', { name: 'Pinned items' })).toBeInTheDocument();
    await user.hover(pinnedRegion().getByRole('link', { name: 'Explore' }));
    expect(pinnedRegion().getByLabelText('Unpin Explore')).toContainElement(
      screen.getAllByTestId('icon-gf-pin-filled')[0]
    );
    expect(screen.queryByRole('link', { name: 'Bookmarks' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Customise navigation' })).not.toBeInTheDocument();
    expect(reportExperimentView).not.toHaveBeenCalled();
  });

  it.each([false, true])('keeps legacy bookmarks when IA is off and the old flag is %s', async (oldFlag) => {
    setTestFlags({ [IA_FLAG]: false, [OLD_FLAG]: oldFlag });
    const { user } = renderMegaMenu({ bookmarkUrls: ['/explore', '/orphaned-not-in-nav'] });
    await user.click(await screen.findByRole('button', { name: 'Expand section: Bookmarks' }));
    const bookmarks = within(screen.getByRole('link', { name: 'Bookmarks' }).closest('li')!);
    expect(bookmarks.getByRole('link', { name: 'Explore' })).toBeInTheDocument();
    const navExplore = within(screen.getByRole('list', { name: 'Navigation' }))
      .getAllByRole('link', { name: 'Explore' })
      .at(-1)!;
    await user.hover(navExplore);
    expect(screen.getAllByLabelText('Bookmark Explore')[0]).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Pinned items' })).not.toBeInTheDocument();
  });

  it('toggles legacy bookmarks immediately', async () => {
    setTestFlags({ [IA_FLAG]: false });
    const { user } = renderMegaMenu();
    await user.hover(await screen.findByRole('link', { name: 'Explore' }));
    await user.click(pinControl('Bookmark Explore'));
    await waitFor(() => expect(mockUserPreferences.navbar?.bookmarkUrls).toEqual(['/explore']));
    expect(await screen.findByRole('button', { name: 'Expand section: Bookmarks' })).toBeInTheDocument();
  });

  it('ignores stored hiding/order while preserving pins and removing edit controls', async () => {
    window.localStorage.setItem(HIDDEN_KEY, JSON.stringify(['explore']));
    window.localStorage.setItem(ORDER_KEY, JSON.stringify(['cfg', 'explore']));
    renderMegaMenu({ bookmarkUrls: ['/admin', '/explore'] });
    await screen.findByRole('list', { name: 'Pinned items' });
    const links = within(screen.getByRole('list', { name: 'Navigation' }))
      .getAllByRole('link')
      .map((el) => el.textContent);
    expect(links.indexOf('Explore')).toBeLessThan(links.indexOf('Administration'));
    expect(
      pinnedRegion()
        .getAllByRole('link')
        .map((el) => el.textContent)
    ).toEqual(['Administration', 'Explore']);
    const labels = screen.getAllByRole('button', { hidden: true }).map((b) => b.getAttribute('aria-label'));
    expect(
      labels.some((label) => /^(Hide |Show |Reorder |Reset |Cancel$|Done$|Customise navigation$)/.test(label ?? ''))
    ).toBe(false);
    expect(mockUserPreferences.navbar?.bookmarkUrls).toEqual(['/admin', '/explore']);
    expect(window.localStorage.getItem(HIDDEN_KEY)).toBe('["explore"]');
  });

  it('shows saved breadcrumbs with a divider and retains the original navigation item', async () => {
    const { user } = renderMegaMenu({ bookmarkUrls: ['/playlists'] });
    await screen.findByRole('list', { name: 'Pinned items' });
    expect(pinnedRegion().getByRole('link', { name: /Dashboards.*Playlists/ })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Expand section: Dashboards' }));
    expect(screen.getAllByText('Playlists')).toHaveLength(2);
    const divider = screen.getByRole('list', { name: 'Pinned items' }).parentElement?.nextElementSibling;
    expect(divider).toHaveRole('separator');
    expect(divider?.nextElementSibling).toBe(screen.getByRole('list', { name: 'Navigation' }));
  });

  it.each([
    { name: 'Explore', url: '/explore' },
    { name: 'Dashboards', url: '/dashboards' },
    { name: 'Playlists', url: '/playlists' },
  ])('pins $name immediately and keeps both copies after reopening', async ({ name, url }) => {
    const { user, unmount } = renderMegaMenu();
    await screen.findByRole('link', { name: 'Explore' });
    if (name === 'Playlists') {
      await user.click(screen.getByRole('button', { name: 'Expand section: Dashboards' }));
    }
    await user.hover(screen.getByRole('link', { name }));
    await user.click(pinControl(`Pin ${name}`));
    await waitFor(() => expect(mockUserPreferences.navbar?.bookmarkUrls).toEqual([url]));
    expect(pinnedRegion().getByRole('link', { name: new RegExp(name) })).toBeInTheDocument();
    expect(reportInteraction).toHaveBeenCalledWith('grafana_nav_item_pinned', { path: url });
    unmount();
    renderMegaMenu({ bookmarkUrls: [url] });
    await screen.findByRole('list', { name: 'Pinned items' });
    expect(pinnedRegion().getByRole('link', { name: new RegExp(name) })).toBeInTheDocument();
  });

  it('unpins from the breadcrumb without navigating or closing the menu', async () => {
    const onClose = jest.fn();
    const { user } = renderMegaMenu({ bookmarkUrls: ['/playlists'], onClose });
    await screen.findByRole('list', { name: 'Pinned items' });
    await user.hover(pinnedRegion().getByRole('link', { name: /Playlists/ }));
    await user.click(pinnedRegion().getByLabelText('Unpin Playlists'));
    await waitFor(() => expect(mockUserPreferences.navbar?.bookmarkUrls).toEqual([]));
    expect(screen.getByRole('link', { name: 'Dashboards' })).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Pinned items' })).not.toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
    expect(reportInteraction).toHaveBeenCalledWith('grafana_nav_item_unpinned', { path: '/playlists' });
  });

  it('unpins using the original navigation copy', async () => {
    const { user } = renderMegaMenu({ bookmarkUrls: ['/explore'] });
    await screen.findByRole('list', { name: 'Pinned items' });
    const nav = within(screen.getByRole('list', { name: 'Navigation' }));
    await user.hover(nav.getByRole('link', { name: 'Explore' }));
    await user.click(nav.getByLabelText('Unpin Explore'));
    await waitFor(() => expect(mockUserPreferences.navbar?.bookmarkUrls).toEqual([]));
    expect(nav.getByRole('link', { name: 'Explore' })).toBeInTheDocument();
  });

  it('pins Starred as an independently collapsible section, not its individual children', async () => {
    const { user } = renderMegaMenu();
    await user.hover(await screen.findByRole('link', { name: 'Starred' }));
    await user.click(pinControl('Pin Starred'));
    await screen.findByRole('list', { name: 'Pinned items' });
    expect(await pinnedRegion().findByRole('link', { name: STARRED_DASHBOARD.name })).toBeInTheDocument();
    const nav = within(screen.getByRole('list', { name: 'Navigation' }));
    expect(nav.getByRole('button', { name: 'Expand section: Starred' })).toHaveAttribute('aria-expanded', 'false');
    await user.click(pinnedRegion().getByRole('button', { name: 'Collapse section: Starred' }));
    await user.click(nav.getByRole('button', { name: 'Expand section: Starred' }));
    expect(nav.getByRole('link', { name: STARRED_DASHBOARD.name })).toBeInTheDocument();
    expect(screen.queryByLabelText(`Pin ${STARRED_DASHBOARD.name}`)).not.toBeInTheDocument();
    expect(mockUserPreferences.navbar?.bookmarkUrls).toEqual(['/dashboards?starred']);
  });

  it('disables all pin controls during a write and prevents overlapping changes', async () => {
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const patch = jest.fn(async () => {
      await gate;
      return HttpResponse.json({});
    });
    server.use(customPatchUserPreferencesHandler(patch));
    const { user } = renderMegaMenu({ bookmarkUrls: ['/explore'] });
    await screen.findByRole('list', { name: 'Pinned items' });
    await user.hover(screen.getByRole('link', { name: 'Dashboards' }));
    await user.click(pinControl('Pin Dashboards'));
    await waitFor(() => expect(pinControl('Pin Dashboards')).toBeDisabled());
    expect(pinnedRegion().getByLabelText('Unpin Explore')).toBeDisabled();
    await user.click(pinControl('Pin Administration'));
    expect(patch).toHaveBeenCalledTimes(1);
    await act(async () => release());
    expect(await pinnedRegion().findByRole('link', { name: 'Dashboards' })).toBeInTheDocument();
  });

  it('keeps successful pins on write failure and permits retrying', async () => {
    server.use(customPatchUserPreferencesHandler(() => HttpResponse.json({ message: 'nope' }, { status: 500 })));
    const { user, store } = renderMegaMenu({ bookmarkUrls: ['/explore'] });
    await screen.findByRole('list', { name: 'Pinned items' });
    await user.hover(screen.getByRole('link', { name: 'Dashboards' }));
    await user.click(pinControl('Pin Dashboards'));
    await waitFor(() =>
      expect(Object.values(store?.getState().appNotifications.byId ?? {})).toEqual(
        expect.arrayContaining([expect.objectContaining({ title: 'Failed to update pinned menu items' })])
      )
    );
    await waitFor(() => expect(pinControl('Pin Dashboards')).toBeEnabled());
    expect(mockUserPreferences.navbar?.bookmarkUrls).toEqual(['/explore']);
    expect(pinnedRegion().getByRole('link', { name: 'Explore' })).toBeInTheDocument();
    expect(reportInteraction).not.toHaveBeenCalledWith('grafana_nav_item_pinned', expect.anything());
    server.resetHandlers();
    await user.click(pinControl('Pin Dashboards'));
    await waitFor(() => expect(mockUserPreferences.navbar?.bookmarkUrls).toEqual(['/explore', '/dashboards']));
  });

  it('keeps navigation usable for anonymous users without pin actions', async () => {
    contextSrv.isSignedIn = false;
    contextSrv.user.isSignedIn = false;
    renderMegaMenu();
    expect(await screen.findByRole('link', { name: 'Explore' })).toBeInTheDocument();
    expect(screen.queryByLabelText('Pin Explore')).not.toBeInTheDocument();
  });

  it('preserves ordinary navigation analytics without experiment metadata', async () => {
    const { user } = renderMegaMenu();
    await user.click(await screen.findByRole('link', { name: 'Explore' }));
    expect(reportInteraction).toHaveBeenCalledWith('grafana_navigation_item_clicked', {
      path: '/explore',
      menuIsDocked: false,
      itemIsBookmarked: false,
      itemIsStarred: false,
      itemKind: undefined,
      isNew: undefined,
    });
    expect(reportExperimentView).not.toHaveBeenCalled();
  });

  it('retains dock/undock without customisation controls', async () => {
    const chrome = new AppChromeService();
    const { user } = renderMegaMenu({ chrome });
    await screen.findByRole('link', { name: 'Explore' });
    await user.click(screen.getByLabelText('Dock menu'));
    expect(chrome.state.getValue().megaMenuDocked).toBe(true);
    await user.click(screen.getByLabelText('Undock menu'));
    expect(chrome.state.getValue().megaMenuDocked).toBe(false);
  });

  describe('information architecture refresh exclusions', () => {
    let originalAppSubUrl: string;
    beforeEach(() => {
      originalAppSubUrl = config.appSubUrl;
      HIDDEN_NAV_ITEMS.add('child2');
      HIDDEN_NAV_ITEMS.add('dashboards/playlists');
    });
    afterEach(() => {
      config.appSubUrl = originalAppSubUrl;
      HIDDEN_NAV_ITEMS.delete('child2');
      HIDDEN_NAV_ITEMS.delete('dashboards/playlists');
    });

    it.each(['', '/grafana'])('excludes URL and ID keys under subpath "%s", including pins', async (appSubUrl) => {
      config.appSubUrl = appSubUrl;
      const { user } = renderMegaMenu({
        bookmarkUrls: [`${appSubUrl}/playlists`],
        navBarTree: [
          {
            id: 'plugin-page-grafana-adaptive-metrics-app',
            text: 'Adaptive Metrics',
            url: `${appSubUrl}/a/grafana-adaptive-metrics-app/overview`,
            children: [
              { text: 'Configuration', url: `${appSubUrl}/a/grafana-adaptive-metrics-app/configuration` },
              { id: 'dashboards/playlists', text: 'Playlists', url: `${appSubUrl}/playlists` },
              { text: 'Customizations', url: `${appSubUrl}/a/grafana-adaptive-metrics-app/customizations` },
            ],
          },
        ],
      });
      await user.click(await screen.findByRole('button', { name: 'Expand section: Adaptive Metrics' }));
      expect(screen.getByRole('link', { name: 'Customizations' })).toBeInTheDocument();
      expect(screen.queryByRole('link', { name: 'Configuration' })).not.toBeInTheDocument();
      expect(screen.queryByRole('link', { name: 'Playlists' })).not.toBeInTheDocument();
      expect(screen.queryByRole('list', { name: 'Pinned items' })).not.toBeInTheDocument();
    });

    it.each([false, true])('applies hard-coded exclusions only with IA refresh: %s', async (enabled) => {
      setTestFlags({ [IA_FLAG]: enabled });
      const { user } = renderMegaMenu({ navBarTree: nestedNavTree });
      await user.click(await screen.findByRole('button', { name: 'Expand section: Section name' }));
      await user.click(screen.getByRole('button', { name: 'Expand section: Child1' }));
      expect(screen.getByRole('link', { name: 'Grandchild1' })).toBeInTheDocument();
      expect(Boolean(screen.queryByRole('link', { name: 'Child2' }))).toBe(!enabled);
    });
  });

  it('distinguishes a same-named starred folder and dashboard by their icons', async () => {
    setMockStarredFolders([folderB.item.uid]);
    setupSearcher([
      { ...STARRED_DASHBOARD, name: 'Shared Name' },
      { uid: folderB.item.uid, name: 'Shared Name', url: `/dashboards/f/${folderB.item.uid}`, kind: 'folder' },
    ]);
    renderMegaMenu();
    await userEvent.click(await screen.findByRole('button', { name: 'Expand section: Starred' }));
    const starred = within(screen.getByRole('link', { name: 'Starred' }).closest('li')!);
    await waitFor(() => expect(starred.getAllByRole('link', { name: 'Shared Name' })).toHaveLength(2));
    expect(starred.getByTitle('Dashboard')).toBe(starred.getByTestId('icon-apps'));
    expect(starred.getByTitle('Folder')).toBe(starred.getByTestId('icon-folder'));
  });

  describe('administration section nav', () => {
    const administrationTree: NavModelItem[] = [
      { id: 'dashboards', text: 'Dashboards', url: '/dashboards' },
      {
        id: 'cfg',
        text: 'Administration',
        url: '/admin',
        icon: 'cog',
        children: [
          {
            id: 'cfg/general',
            text: 'General',
            url: '/admin/general',
            children: [{ id: 'org-settings', text: 'Default preferences', url: '/org' }],
          },
          {
            id: 'cfg/access',
            text: 'Users and access',
            url: '/admin/access',
            children: [{ id: 'global-users', text: 'Users', url: '/admin/users' }],
          },
        ],
      },
    ];

    it.each([false, true])(
      'shows Administration as a single row without destinations when the flag is on, regardless of the refresh flag: refresh %s',
      async (refresh) => {
        setTestFlags({ 'grafana.navigationAdminSubNav': true, 'grafana.navigationInfoArchRefresh': refresh });
        renderMegaMenu({ navBarTree: administrationTree });

        expect(await screen.findByRole('link', { name: 'Administration' })).toHaveAttribute('href', '/admin');
        expect(screen.queryByRole('button', { name: 'Expand section: Administration' })).not.toBeInTheDocument();
        expect(screen.queryByRole('link', { name: 'General' })).not.toBeInTheDocument();
        expect(screen.queryByRole('link', { name: 'Users and access' })).not.toBeInTheDocument();
      }
    );

    it('lists its destinations as before when the flag is off', async () => {
      setTestFlags({ 'grafana.navigationAdminSubNav': false });
      const { user } = renderMegaMenu({ navBarTree: administrationTree });

      await user.click(await screen.findByRole('button', { name: 'Expand section: Administration' }));

      expect(screen.getByRole('link', { name: 'General' })).toBeInTheDocument();
      expect(screen.getByRole('link', { name: 'Users and access' })).toBeInTheDocument();
    });

    it('leaves other sections with destinations alone when the flag is on', async () => {
      setTestFlags({ 'grafana.navigationAdminSubNav': true });
      const { user } = renderMegaMenu({ navBarTree: nestedNavTree });

      await user.click(await screen.findByRole('button', { name: 'Expand section: Section name' }));

      expect(await screen.findByRole('link', { name: 'Child1' })).toBeInTheDocument();
    });
  });

  describe('plugin section', () => {
    // Built once: a new component type per render would remount the section.
    const conversationsSection = createComponentWithMeta<Partial<MegaMenuSectionProps> & JSX.IntrinsicAttributes>(
      {
        pluginId: 'grafana-assistant-app',
        title: 'Conversations',
        component: () => <div>Conversations section</div>,
      },
      PluginExtensionPoints.MegaMenuSection
    );

    beforeEach(() => {
      setPluginComponentsHook(({ extensionPointId }) => ({
        isLoading: false,
        components: extensionPointId === PluginExtensionPoints.MegaMenuSection ? [conversationsSection] : [],
      }));
    });

    afterEach(() => {
      setPluginComponentsHook(() => ({ components: [], isLoading: false }));
    });

    it('shows the Assistant section below the navigation', async () => {
      renderMegaMenu();

      const section = await screen.findByTestId('mega-menu-section');
      expect(within(section).getByText('Conversations section')).toBeInTheDocument();
    });

    describe('with the menu action', () => {
      const follows = (first: HTMLElement, second: HTMLElement) =>
        Boolean(first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING);
      const showSection = (component: () => JSX.Element | null) => {
        const plugged = createComponentWithMeta<Partial<MegaMenuSectionProps> & JSX.IntrinsicAttributes>(
          { pluginId: 'grafana-assistant-app', title: 'Conversations', component },
          PluginExtensionPoints.MegaMenuSection
        );
        setPluginComponentsHook(({ extensionPointId }) => ({
          isLoading: false,
          components: extensionPointId === PluginExtensionPoints.MegaMenuSection ? [plugged] : [],
        }));
      };

      beforeEach(() => {
        mockMenuAction = true;
      });

      afterEach(() => {
        mockMenuAction = false;
      });

      it('puts it below the section, which would otherwise hide the end of the navigation', async () => {
        renderMegaMenu();
        const section = await screen.findByTestId('mega-menu-section');
        await within(section).findByText('Conversations section');

        const [action] = await screen.findAllByRole('button', { name: 'Pro plan' });
        expect(screen.getAllByRole('button', { name: 'Pro plan' })).toHaveLength(1);
        expect(follows(section, action)).toBe(true);
        expect(
          within(screen.getByRole('list', { name: 'Navigation' }).parentElement!).queryByText('Pro plan')
        ).toBeNull();
      });

      it('divides it from the section, which scrolls', async () => {
        renderMegaMenu();
        const section = await screen.findByTestId('mega-menu-section');
        await within(section).findByText('Conversations section');
        const action = screen.getByRole('button', { name: 'Pro plan' });

        const between = screen
          .getAllByRole('separator')
          .filter((separator) => follows(section, separator) && follows(separator, action));
        expect(between).toHaveLength(1);
      });

      it('keeps it at the end of the navigation while the section shows nothing', async () => {
        showSection(() => null);
        renderMegaMenu();

        const action = await screen.findByRole('button', { name: 'Pro plan' });
        expect(follows(action, screen.getByTestId('mega-menu-section'))).toBe(true);
      });

      it('moves it below the section once the section shows something', async () => {
        // As the Assistant does: nothing until its flags load.
        showSection(function LateSection() {
          const [shown, setShown] = useState(false);
          useEffect(() => setShown(true), []);
          return shown ? <div>Conversations section</div> : null;
        });
        renderMegaMenu();
        const section = await screen.findByTestId('mega-menu-section');
        await within(section).findByText('Conversations section');

        await waitFor(() => expect(follows(section, screen.getByRole('button', { name: 'Pro plan' }))).toBe(true));
      });
    });

    describe('resizing the navigation above it', () => {
      let rectSpy: jest.SpyInstance;

      /**
       * jsdom has no layout, so the panes measure what the splitter's inline styles ask for: an 800px menu, and a
       * navigation 400px tall by its content, at least 160px and at most 640px, as the section keeps 160px too.
       */
      const measuredHeight = (element: HTMLElement) => {
        const handle = screen.queryByRole('separator', { name: 'Resize navigation' });
        if (handle?.parentElement === element) {
          return 800;
        }
        if (handle && element.id === handle.getAttribute('aria-controls')) {
          if (element.style.flexGrow === '100') {
            return 640;
          }
          if (['0', '0px'].includes(element.style.flexBasis)) {
            return 160;
          }
          return parseFloat(element.style.flexBasis) || 400;
        }
        return 0;
      };

      beforeEach(() => {
        // The section starts folded, without the handle; these users have unfolded it.
        window.localStorage.setItem(MEGA_MENU_SECTION_COLLAPSED_STORAGE_KEY, 'false');
        rectSpy = jest.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
          this: HTMLElement
        ) {
          const height = measuredHeight(this);
          // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- a measured box without toJSON
          return { x: 0, y: 0, top: 0, left: 0, width: 320, height, right: 320, bottom: height } as DOMRect;
        });
      });

      afterEach(() => {
        rectSpy.mockRestore();
      });

      const findHandle = async () => {
        const handle = await screen.findByRole('separator', { name: 'Resize navigation' });
        handle.setPointerCapture = jest.fn();
        handle.releasePointerCapture = jest.fn();
        return handle;
      };
      const navigationPane = (handle: HTMLElement) => document.getElementById(handle.getAttribute('aria-controls')!)!;
      const storedHeight = () => window.localStorage.getItem(MEGA_MENU_NAV_HEIGHT_STORAGE_KEY);

      it('keeps the navigation at its own height until the handle is dragged, then remembers the height', async () => {
        const { user } = renderMegaMenu();
        const handle = await findHandle();
        expect(navigationPane(handle)).toHaveStyle({ flexBasis: 'auto' });

        await user.pointer([
          { keys: '[MouseLeft>]', target: handle, coords: { clientX: 0, clientY: 500 } },
          { target: handle, coords: { clientX: 0, clientY: 400 } },
          { keys: '[/MouseLeft]', target: handle, coords: { clientX: 0, clientY: 400 } },
        ]);

        expect(navigationPane(handle)).toHaveStyle({ flexBasis: '300px' });
        expect(storedHeight()).toBe('300');
      });

      it('opens with the height the navigation was given, and a double-click gives it its own height back', async () => {
        window.localStorage.setItem(MEGA_MENU_NAV_HEIGHT_STORAGE_KEY, '300');
        const { user } = renderMegaMenu();
        const handle = await findHandle();
        expect(navigationPane(handle)).toHaveStyle({ flexBasis: '300px' });

        await user.dblClick(handle);

        expect(navigationPane(handle)).toHaveStyle({ flexBasis: 'auto' });
        expect(storedHeight()).toBeNull();
      });

      it('starts a drag without selecting text, which would have the browser cancel it', async () => {
        renderMegaMenu();
        const handle = await findHandle();

        // `false`: the press was default-prevented.
        expect(fireEvent.pointerDown(handle, { button: 0 })).toBe(false);
      });

      it('does not pin the navigation when the handle is only clicked', async () => {
        const { user } = renderMegaMenu();
        const handle = await findHandle();

        await user.click(handle);

        expect(navigationPane(handle)).toHaveStyle({ flexBasis: 'auto' });
        expect(storedHeight()).toBeNull();
      });

      // 30% for the section, less the 32px handle.
      const openingLimit = { maxHeight: 'calc(70% - 32px)' };

      it('opens the section to at least 30% of the menu until the navigation is resized', async () => {
        const { user } = renderMegaMenu();
        const handle = await findHandle();
        expect(navigationPane(handle)).toHaveStyle(openingLimit);

        await user.pointer([
          { keys: '[MouseLeft>]', target: handle, coords: { clientX: 0, clientY: 500 } },
          { target: handle, coords: { clientX: 0, clientY: 600 } },
          { keys: '[/MouseLeft]', target: handle, coords: { clientX: 0, clientY: 600 } },
        ]);

        expect(navigationPane(handle)).toHaveStyle({ flexBasis: '500px' });
        expect(navigationPane(handle)).not.toHaveStyle(openingLimit);
      });

      it('lifts that limit while the handle is pressed, so a drag can still leave the section 160px', async () => {
        const { user } = renderMegaMenu();
        const handle = await findHandle();

        await user.pointer({ keys: '[MouseLeft>]', target: handle, coords: { clientX: 0, clientY: 500 } });
        expect(navigationPane(handle)).not.toHaveStyle(openingLimit);

        // Only clicked: the navigation keeps its own height, and the limit is back.
        await user.pointer({ keys: '[/MouseLeft]', target: handle, coords: { clientX: 0, clientY: 500 } });
        expect(navigationPane(handle)).toHaveStyle(openingLimit);
      });

      it('lifts it for the arrow keys that move the handle, and for no other key', async () => {
        const { user } = renderMegaMenu();
        const handle = await findHandle();
        handle.focus();

        await user.keyboard('{Home}');
        expect(navigationPane(handle)).toHaveStyle(openingLimit);

        await user.keyboard('{ArrowDown>}');
        expect(navigationPane(handle)).not.toHaveStyle(openingLimit);
        await user.keyboard('{/ArrowDown}');
      });

      it('gives the limit back when a double-click gives the navigation its own height', async () => {
        window.localStorage.setItem(MEGA_MENU_NAV_HEIGHT_STORAGE_KEY, '300');
        const { user } = renderMegaMenu();
        const handle = await findHandle();
        expect(navigationPane(handle)).not.toHaveStyle(openingLimit);

        await user.dblClick(handle);

        expect(navigationPane(handle)).toHaveStyle(openingLimit);
      });

      it('keeps the navigation and the section at least 160px tall, whichever way the handle is dragged', async () => {
        renderMegaMenu();
        const handle = await findHandle();

        // The same fixed height both ways, so the limits match, on a tall screen as on a short one.
        expect(document.getElementById(handle.getAttribute('aria-controls') ?? '')).toHaveStyle({
          minHeight: '160px',
        });
        expect(screen.getByTestId('mega-menu-section')).toHaveStyle({ minHeight: '160px' });
      });
    });

    describe('folding it to its heading', () => {
      // Built once: a new component type per render would remount the section.
      const foldableSection = createComponentWithMeta<Partial<MegaMenuSectionProps> & JSX.IntrinsicAttributes>(
        {
          pluginId: 'grafana-assistant-app',
          title: 'Conversations',
          component: ({ collapsed, onCollapsedChange }) => (
            <button type="button" aria-expanded={!collapsed} onClick={() => onCollapsedChange?.(!collapsed)}>
              Conversations
            </button>
          ),
        },
        PluginExtensionPoints.MegaMenuSection
      );
      const storedCollapsed = () => window.localStorage.getItem(MEGA_MENU_SECTION_COLLAPSED_STORAGE_KEY);

      beforeEach(() => {
        setPluginComponentsHook(({ extensionPointId }) => ({
          isLoading: false,
          components: extensionPointId === PluginExtensionPoints.MegaMenuSection ? [foldableSection] : [],
        }));
      });

      it('starts folded, without the resize handle, then unfolds and folds from the section and remembers it', async () => {
        const { user } = renderMegaMenu();
        const toggle = await screen.findByRole('button', { name: 'Conversations' });
        expect(toggle).toHaveAttribute('aria-expanded', 'false');
        expect(screen.queryByRole('separator', { name: 'Resize navigation' })).not.toBeInTheDocument();

        await user.click(toggle);

        expect(toggle).toHaveAttribute('aria-expanded', 'true');
        expect(screen.getByRole('separator', { name: 'Resize navigation' })).toBeInTheDocument();
        expect(storedCollapsed()).toBe('false');

        await user.click(toggle);

        expect(toggle).toHaveAttribute('aria-expanded', 'false');
        expect(screen.queryByRole('separator', { name: 'Resize navigation' })).not.toBeInTheDocument();
        expect(storedCollapsed()).toBe('true');
      });

      it('opens with the section unfolded when the user left it unfolded', async () => {
        window.localStorage.setItem(MEGA_MENU_SECTION_COLLAPSED_STORAGE_KEY, 'false');
        renderMegaMenu();

        expect(await screen.findByRole('button', { name: 'Conversations' })).toHaveAttribute('aria-expanded', 'true');
        expect(screen.getByRole('separator', { name: 'Resize navigation' })).toBeInTheDocument();
      });
    });
  });

  it('renders a starred app object with its kind icon titled for screen readers, linking into the plugin', async () => {
    setMockStarredDashboards([]);
    setMockStarred(MOCK_APP_KIND.group, MOCK_APP_KIND.kind, ['t1']);
    server.use(...getAppKindHandlers(MOCK_APP_KIND, [{ name: 't1', title: 'Capacity review' }]));
    setupSearcher([]);

    const { user } = renderMegaMenu();

    await user.click(await screen.findByRole('button', { name: 'Expand section: Starred' }));

    // Waits on the row's text: a role query polled over the whole menu is slow
    await screen.findByText('Capacity review');
    const starredSection = within(screen.getByRole('link', { name: 'Starred' }).closest('li')!);
    expect(starredSection.getByRole('link', { name: 'Capacity review' })).toHaveAttribute(
      'href',
      '/a/test-things-app/things/t1'
    );

    // The kind icon doubles as the row's accessible kind, like the dashboard/folder icons do.
    expect(starredSection.getByTitle('Thing')).toBe(starredSection.getByTestId('icon-cube'));
  });

  it('reports a click on a starred row as a click on a starred item of its kind', async () => {
    const { user } = renderMegaMenu();

    await user.click(await screen.findByRole('button', { name: 'Expand section: Starred' }));
    // Waits on the row's text: a role query polled over the whole menu is slow
    await screen.findByText(STARRED_DASHBOARD.name);
    const starredSection = within(screen.getByRole('link', { name: 'Starred' }).closest('li')!);
    await user.click(starredSection.getByRole('link', { name: STARRED_DASHBOARD.name }));

    expect(reportInteraction).toHaveBeenCalledWith(
      'grafana_navigation_item_clicked',
      expect.objectContaining({ path: STARRED_DASHBOARD.url, itemIsStarred: true, itemKind: 'dashboard' })
    );
  });
});
