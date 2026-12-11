import { type JSX, useEffect, useState } from 'react';
import { testWithAppKind } from 'test/helpers/testWithAppKind';
import { testWithStarsUser } from 'test/helpers/testWithStarsUser';
import { act, fireEvent, render, screen, userEvent, waitFor, within } from 'test/test-utils';

import { type NavModelItem, PluginExtensionPoints } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { config, reportInteraction, setBackendSrv, setPluginComponentsHook } from '@grafana/runtime';
import { getAppKindHandlers } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import {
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

import { MegaMenu } from './MegaMenu';
import { type MegaMenuSectionProps } from './MegaMenuSectionExtensionPoint';
import { navTree, nestedNavTree } from './__mocks__/fixtures';
import {
  MEGA_MENU_NAV_HEIGHT_STORAGE_KEY,
  MEGA_MENU_SECTION_COLLAPSED_STORAGE_KEY,
} from './useMegaMenuSectionSplitter';
import { HIDDEN_NAV_ITEMS } from './utils';

// The org switcher fetches user orgs on mount when signed in, which is irrelevant here.
jest.mock('../OrganizationSwitcher/OrganizationSwitcher', () => ({
  OrganizationSwitcher: () => null,
}));

// The menu's own action comes from the Cloud setup guide; a stand-in shows where the menu puts it.
let mockMenuAction = false;
jest.mock('./MegaMenuExtensionPoint', () => ({
  MegaMenuExtensionPoint: () =>
    mockMenuAction ? jest.requireActual('react').createElement('button', { type: 'button' }, 'Pro plan') : null,
}));

// The searcher resolves starred UIDs to nav rows but has no MSW path, so stub it.
jest.mock('app/features/search/service/searcher');

// Spy on analytics so we can assert a failed save isn't recorded as a successful save.
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
}));

// The starred dashboard the tests use: the stars fixture is seeded with its UID and the searcher
// resolves that UID to this row, so the synced Starred section is populated deterministically.
const [, { dashbdE, folderB }] = getFolderFixtures();
const STARRED_DASHBOARD = {
  uid: dashbdE.item.uid,
  name: dashbdE.item.title,
  url: `/d/${dashbdE.item.uid}`,
  kind: 'dashboard',
};

// Resolves starred uids to nav rows. Accepts a combined dashboard+folder list ({uid,name,url,kind})
// and filters by the requested `name`, so folders and dashboards both round-trip through one searcher.
const setupSearcher = (items = [STARRED_DASHBOARD]) => {
  const search = jest.fn(({ name }: { name: string[] }) => {
    const rows = items.filter((d) => name.includes(d.uid));
    return Promise.resolve({ view: { length: rows.length, get: (i: number) => rows[i], toArray: () => rows } });
  });
  jest.mocked(getGrafanaSearcher).mockReturnValue({ search } as unknown as ReturnType<typeof getGrafanaSearcher>);
};

setBackendSrv(backendSrv);
setupMockServer();

const seedBookmarks = (bookmarkUrls: string[] = []) => {
  setMockUserPreferences({ navbar: { bookmarkUrls } });
};

const renderMegaMenu = ({
  navBarTree = navTree,
  bookmarkUrls = [],
}: {
  navBarTree?: NavModelItem[];
  bookmarkUrls?: string[];
} = {}) => {
  seedBookmarks(bookmarkUrls);

  return render(<MegaMenu onClose={() => {}} />, { preloadedState: { navBarTree } });
};

testWithStarsUser();
testWithAppKind();

describe('MegaMenu', () => {
  beforeEach(() => {
    // Seed one starred dashboard and the searcher that resolves it, so the real starred-items sync
    // populates the Starred section deterministically (the stars query runs regardless of sign-in).
    setMockStarredDashboards([STARRED_DASHBOARD.uid]);
    setupSearcher();
  });

  afterEach(async () => {
    window.localStorage.clear();
    // Wrap in act() because setTestFlags fires OpenFeature events that trigger React state
    // updates while the component is still mounted (RTL cleanup runs in a separate afterEach).
    await act(async () => {
      setTestFlags({});
    });
    jest.clearAllMocks();
  });

  it('should render component', async () => {
    renderMegaMenu({ navBarTree: nestedNavTree });

    expect(await screen.findByTestId(selectors.components.NavMenu.Menu)).toBeInTheDocument();
    expect(await screen.findByRole('link', { name: 'Section name' })).toBeInTheDocument();
  });

  it('puts the resize handle after the navigation it resizes', async () => {
    setTestFlags({ 'grafana.megaMenuResizable': true });
    renderMegaMenu({ navBarTree: nestedNavTree });

    const nav = await screen.findByRole('navigation', { name: 'Navigation' });
    const handle = await screen.findByRole('separator', { name: 'Resize menu' });

    expect(handle).toHaveAttribute('aria-controls', nav.id);
    expect(nav.compareDocumentPosition(handle) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('should render children', async () => {
    renderMegaMenu({ navBarTree: nestedNavTree });
    await userEvent.click(await screen.findByRole('button', { name: 'Expand section: Section name' }));
    expect(await screen.findByRole('link', { name: 'Child1' })).toBeInTheDocument();
    expect(await screen.findByRole('link', { name: 'Child2' })).toBeInTheDocument();
  });

  it('should render grandchildren', async () => {
    renderMegaMenu({ navBarTree: nestedNavTree });
    await userEvent.click(await screen.findByRole('button', { name: 'Expand section: Section name' }));
    expect(await screen.findByRole('link', { name: 'Child1' })).toBeInTheDocument();
    await userEvent.click(await screen.findByRole('button', { name: 'Expand section: Child1' }));
    expect(await screen.findByRole('link', { name: 'Grandchild1' })).toBeInTheDocument();
    expect(await screen.findByRole('link', { name: 'Child2' })).toBeInTheDocument();
  });

  it('should filter out profile', async () => {
    renderMegaMenu({ navBarTree: nestedNavTree });

    expect(screen.queryByLabelText('Profile')).not.toBeInTheDocument();
  });

  it('should filter out home', async () => {
    renderMegaMenu({ navBarTree: nestedNavTree });

    expect(await screen.findByRole('link', { name: 'Section name' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Home' })).not.toBeInTheDocument();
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

    it.each(['', '/grafana'])(
      'hides plugin URL keys while preserving ID keys under subpath "%s"',
      async (appSubUrl) => {
        config.appSubUrl = appSubUrl;
        setTestFlags({ 'grafana.navigationInfoArchRefresh': true });
        const { user } = renderMegaMenu({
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
            { id: 'home', text: 'Home', url: `${appSubUrl}/` },
          ],
        });

        await user.click(await screen.findByRole('button', { name: 'Expand section: Adaptive Metrics' }));

        expect(screen.getByRole('link', { name: 'Customizations' })).toBeInTheDocument();
        expect(screen.queryByRole('link', { name: 'Configuration' })).not.toBeInTheDocument();
        expect(screen.queryByRole('link', { name: 'Playlists' })).not.toBeInTheDocument();
        expect(screen.queryByRole('link', { name: 'Home' })).not.toBeInTheDocument();
      }
    );

    it.each([false, true])(
      'applies hard-coded exclusions only when the refresh flag is enabled: %s',
      async (enabled) => {
        setTestFlags({ 'grafana.navigationInfoArchRefresh': enabled });
        const { user } = renderMegaMenu({ navBarTree: nestedNavTree });

        await user.click(await screen.findByRole('button', { name: 'Expand section: Section name' }));
        await user.click(screen.getByRole('button', { name: 'Expand section: Child1' }));

        expect(screen.getByRole('link', { name: 'Grandchild1' })).toBeInTheDocument();
        if (enabled) {
          expect(screen.queryByRole('link', { name: 'Child2' })).not.toBeInTheDocument();
        } else {
          expect(screen.getByRole('link', { name: 'Child2' })).toBeInTheDocument();
        }
        expect(screen.queryByRole('link', { name: 'Home' })).not.toBeInTheDocument();
      }
    );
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

  it('toggles legacy bookmarks immediately', async () => {
    contextSrv.isSignedIn = true;
    contextSrv.user.isSignedIn = true;
    const { user } = renderMegaMenu();
    await user.hover(await screen.findByRole('link', { name: 'Explore' }));
    await user.click(screen.getByLabelText('Bookmark Explore'));
    await waitFor(() => expect(mockUserPreferences.navbar?.bookmarkUrls).toEqual(['/explore']));
    expect(await screen.findByRole('button', { name: 'Expand section: Bookmarks' })).toBeInTheDocument();
    contextSrv.isSignedIn = false;
    contextSrv.user.isSignedIn = false;
  });

  it('keeps navigation usable for anonymous users without bookmark actions', async () => {
    contextSrv.isSignedIn = false;
    contextSrv.user.isSignedIn = false;
    renderMegaMenu();
    expect(await screen.findByRole('link', { name: 'Explore' })).toBeInTheDocument();
    expect(screen.queryByLabelText('Bookmark Explore')).not.toBeInTheDocument();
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

  describe('empty Starred and Bookmarks sections', () => {
    beforeEach(() => {
      setTestFlags({ 'grafana.navigationInfoArchRefresh': true });
      contextSrv.isSignedIn = true;
      contextSrv.user.isSignedIn = true;
    });

    afterEach(() => {
      contextSrv.isSignedIn = false;
      contextSrv.user.isSignedIn = false;
    });

    it('keeps both empty sections when the refresh flag is off', async () => {
      setTestFlags({ 'grafana.navigationInfoArchRefresh': false });
      setMockStarredDashboards([]);
      renderMegaMenu();

      expect(await screen.findByRole('link', { name: 'Bookmarks' })).toBeInTheDocument();
      expect(screen.getByRole('link', { name: 'Starred' })).toBeInTheDocument();
    });

    it('hides both sections when nothing is starred or bookmarked', async () => {
      setMockStarredDashboards([]);
      renderMegaMenu();

      expect(await screen.findByRole('link', { name: 'Explore' })).toBeInTheDocument();
      await waitFor(() => expect(screen.queryByRole('link', { name: 'Starred' })).not.toBeInTheDocument());
      expect(screen.queryByRole('link', { name: 'Bookmarks' })).not.toBeInTheDocument();
    });

    it('shows Starred when something is starred', async () => {
      renderMegaMenu();

      expect(await screen.findByRole('button', { name: 'Expand section: Starred' })).toBeInTheDocument();
    });

    it('keeps Starred visible with its error state when the starred fetch fails', async () => {
      jest.mocked(getGrafanaSearcher).mockReturnValue({
        search: jest.fn(() => Promise.reject(new Error('boom'))),
      } as unknown as ReturnType<typeof getGrafanaSearcher>);
      const { user } = renderMegaMenu({
        navBarTree: navTree.map((item) => (item.id === 'starred' ? { ...item, children: [] } : item)),
      });

      await user.click(await screen.findByRole('button', { name: 'Expand section: Starred' }));
      expect(await screen.findByText('Failed to load items')).toBeInTheDocument();
    });

    it('shows Bookmarks when a bookmark matches a nav item', async () => {
      renderMegaMenu({ bookmarkUrls: ['/explore'] });

      expect(await screen.findByRole('button', { name: 'Expand section: Bookmarks' })).toBeInTheDocument();
    });

    it('hides Bookmarks when the only bookmarks match no nav item', async () => {
      renderMegaMenu({ bookmarkUrls: ['/orphaned-not-in-nav'] });

      expect(await screen.findByRole('link', { name: 'Explore' })).toBeInTheDocument();
      await waitFor(() => expect(screen.queryByRole('link', { name: 'Bookmarks' })).not.toBeInTheDocument());
    });
  });

  it('renders a starred folder and a same-named starred dashboard as two distinct, per-kind-iconed rows', async () => {
    const dashUid = dashbdE.item.uid;
    const folderUid = folderB.item.uid;
    // A folder and a dashboard that share a display name — only the icon tells them apart.
    setMockStarredDashboards([dashUid]);
    setMockStarredFolders([folderUid]);
    setupSearcher([
      { uid: dashUid, name: 'Shared Name', url: `/d/${dashUid}`, kind: 'dashboard' },
      { uid: folderUid, name: 'Shared Name', url: `/dashboards/f/${folderUid}`, kind: 'folder' },
    ]);

    const { user } = renderMegaMenu();

    await user.click(await screen.findByRole('button', { name: 'Expand section: Starred' }));

    // The real sync replaces the placeholder Starred child with both starred items.
    const starredSection = () => within(screen.getByRole('link', { name: 'Starred' }).closest('li')!);
    await waitFor(() => {
      expect(starredSection().getAllByRole('link', { name: 'Shared Name' })).toHaveLength(2);
    });

    // Same name, but the per-kind icons make the two rows distinguishable.
    expect(starredSection().getByTestId('icon-apps')).toBeInTheDocument();
    expect(starredSection().getByTestId('icon-folder')).toBeInTheDocument();

    // The icons also expose the kind as an accessible title (which lifts Icon's aria-hidden),
    // so screen readers don't hear the two rows as identical links.
    expect(starredSection().getByTitle('Dashboard')).toBe(starredSection().getByTestId('icon-apps'));
    expect(starredSection().getByTitle('Folder')).toBe(starredSection().getByTestId('icon-folder'));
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
