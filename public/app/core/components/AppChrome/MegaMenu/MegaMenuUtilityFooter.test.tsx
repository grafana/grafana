import { testWithAppKind } from 'test/helpers/testWithAppKind';
import { testWithStarsUser } from 'test/helpers/testWithStarsUser';
import { act, render, screen } from 'test/test-utils';

import { type NavModelItem, OrgRole } from '@grafana/data';
import { reportInteraction, setBackendSrv } from '@grafana/runtime';
import { setupMockServer } from '@grafana/test-utils/server';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { getGrafanaSearcher } from 'app/features/search/service/searcher';

import { useOrganizations } from '../OrganizationSwitcher/useOrganizations';
import { ProfileDrawersProvider } from '../TopBar/ProfileDrawers';

import { MegaMenu } from './MegaMenu';
import { customisableNavTree } from './__mocks__/fixtures';

// Which plugins serve the sidebar decides whether the Learn menu offers interactive learning.
let mockSidebarPluginIds: string[] = [];
jest.mock('../ExtensionSidebar/ExtensionSidebarProvider', () => {
  const actual = jest.requireActual('../ExtensionSidebar/ExtensionSidebarProvider');
  return {
    ...actual,
    useExtensionSidebarContext: () => ({
      ...actual.useExtensionSidebarContext(),
      availableComponents: new Map(mockSidebarPluginIds.map((id) => [id, { addedComponents: [], addedLinks: [] }])),
    }),
  };
});

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
}));
jest.mock('../OrganizationSwitcher/OrganizationSwitcher', () => ({ OrganizationSwitcher: () => null }));
jest.mock('../OrganizationSwitcher/useOrganizations', () => ({ useOrganizations: jest.fn() }));
jest.mock('app/features/search/service/searcher');

setBackendSrv(backendSrv);
setupMockServer();
testWithStarsUser();
testWithAppKind();

const TOP_NAV_FLAG = 'grafana.moveTopNavToMegaMenu';
const ADMIN_SUB_NAV_FLAG = 'grafana.navigationAdminSubNav';
const FOOTER_FLAGS = { [TOP_NAV_FLAG]: true, [ADMIN_SUB_NAV_FLAG]: true };
const adminNode = customisableNavTree.find((item) => item.id === 'cfg')!;
const knowledgeBase = {
  id: 'plugin-page-grafana-knowledgebase-app',
  text: 'Knowledge Base',
  url: '/a/grafana-knowledgebase-app',
};

const renderMenu = (
  navBarTree: NavModelItem[] = customisableNavTree,
  navIndex: Record<string, NavModelItem> = {},
  withProfile = true,
  onClose = () => {}
) =>
  render(
    <ProfileDrawersProvider>
      <MegaMenu onClose={onClose} />
    </ProfileDrawersProvider>,
    {
      preloadedState: {
        navBarTree,
        navIndex: {
          cfg: adminNode,
          help: { id: 'help', text: 'Help' },
          ...(withProfile && {
            profile: { id: 'profile', text: 'Test User', subTitle: 'test.user@example.com', url: '/profile' },
          }),
          ...navIndex,
        },
      },
    }
  );

describe('MegaMenu top nav footer', () => {
  const originalOrgId = contextSrv.user.orgId;

  beforeEach(() => {
    mockSidebarPluginIds = [];
    jest.mocked(getGrafanaSearcher).mockReturnValue({
      search: jest.fn().mockResolvedValue({ view: { length: 0, get: jest.fn(), toArray: () => [] } }),
    } as unknown as ReturnType<typeof getGrafanaSearcher>);
    jest.mocked(useOrganizations).mockReturnValue({ orgs: [], switchOrganization: jest.fn() });
    contextSrv.isSignedIn = true;
    contextSrv.user.isSignedIn = true;
  });

  afterEach(async () => {
    contextSrv.isSignedIn = false;
    contextSrv.user.isSignedIn = false;
    contextSrv.user.orgId = originalOrgId;
    await act(async () => {
      setTestFlags({});
    });
    jest.clearAllMocks();
  });

  it('puts Admin, Learn and Profile in the footer, and drops the Administration section', async () => {
    setTestFlags(FOOTER_FLAGS);
    renderMenu();

    expect(await screen.findByRole('link', { name: 'Admin' })).toHaveAttribute('href', adminNode.url);
    expect(screen.getByRole('button', { name: 'Learn' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^profile/i })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Administration' })).not.toBeInTheDocument();
  });

  it('keeps the Administration section in the list when the toggle is off', async () => {
    renderMenu();

    expect(await screen.findByRole('link', { name: 'Administration' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Admin' })).not.toBeInTheDocument();
  });

  it('closes the undocked menu when a footer link is followed', async () => {
    setTestFlags(FOOTER_FLAGS);
    const onClose = jest.fn();
    const { user } = renderMenu(customisableNavTree, {}, true, onClose);

    await user.click(await screen.findByRole('button', { name: 'Learn' }));
    expect(onClose).not.toHaveBeenCalled();
    await user.click(await screen.findByRole('menuitem', { name: 'Documentation' }));

    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('closes the undocked menu when a profile menu action is chosen, so its drawer is not left behind it', async () => {
    setTestFlags(FOOTER_FLAGS);
    const onClose = jest.fn();
    const { user } = renderMenu(customisableNavTree, {}, true, onClose);

    await user.click(await screen.findByRole('button', { name: /^profile/i }));
    await user.click(await screen.findByRole('menuitem', { name: 'Change theme' }));

    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('reports clicks on Admin and the Knowledge Base like the navigation rows it replaces', async () => {
    setTestFlags(FOOTER_FLAGS);
    const { user } = renderMenu(customisableNavTree, { [knowledgeBase.id]: knowledgeBase });
    // jsdom cannot follow the links
    const keepPage = (e: Event) => e.preventDefault();
    document.addEventListener('click', keepPage);

    await user.click(await screen.findByRole('link', { name: 'Admin' }));
    expect(reportInteraction).toHaveBeenCalledWith(
      'grafana_navigation_item_clicked',
      expect.objectContaining({ path: adminNode.url })
    );

    await user.click(screen.getByRole('button', { name: 'Learn' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Knowledge Base' }));
    expect(reportInteraction).toHaveBeenCalledWith(
      'grafana_navigation_item_clicked',
      expect.objectContaining({ path: '/a/grafana-knowledgebase-app' })
    );
    document.removeEventListener('click', keepPage);
  });

  it.each([
    ['only the top nav flag', { [TOP_NAV_FLAG]: true }],
    ['only the admin sub nav flag', { [ADMIN_SUB_NAV_FLAG]: true }],
  ])('keeps the footer out with %s', async (_, flags) => {
    setTestFlags(flags);
    renderMenu();

    expect(await screen.findByRole('link', { name: 'Administration' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Learn' })).not.toBeInTheDocument();
  });

  describe('Learn menu', () => {
    it('lists learning, documentation and support when Pathfinder and the Knowledge Base are installed', async () => {
      setTestFlags(FOOTER_FLAGS);
      mockSidebarPluginIds = ['grafana-pathfinder-app'];
      const { user } = renderMenu(customisableNavTree, { [knowledgeBase.id]: knowledgeBase });

      await user.click(await screen.findByRole('button', { name: 'Learn' }));

      expect(await screen.findByRole('menuitem', { name: 'Interactive Learning' })).toHaveAttribute(
        'href',
        '/a/grafana-pathfinder-app'
      );
      expect(screen.getByRole('menuitem', { name: 'My Learning' })).toHaveAttribute(
        'href',
        '/a/grafana-pathfinder-app/browse?view=all'
      );
      expect(screen.getByRole('menuitem', { name: 'Knowledge Base' })).toHaveAttribute(
        'href',
        '/a/grafana-knowledgebase-app'
      );
      expect(screen.getByRole('menuitem', { name: 'Documentation' })).toBeInTheDocument();
      expect(screen.getByRole('menuitem', { name: 'Support' })).toBeInTheDocument();
    });

    it('links to the legacy docs plugin when that is the one installed', async () => {
      setTestFlags(FOOTER_FLAGS);
      mockSidebarPluginIds = ['grafana-grafanadocsplugin-app'];
      const { user } = renderMenu();

      await user.click(await screen.findByRole('button', { name: 'Learn' }));

      expect(await screen.findByRole('menuitem', { name: 'Interactive Learning' })).toHaveAttribute(
        'href',
        '/a/grafana-grafanadocsplugin-app'
      );
      expect(screen.queryByRole('menuitem', { name: 'My Learning' })).not.toBeInTheDocument();
    });

    it('leaves out the learning items whose plugins are not installed', async () => {
      setTestFlags(FOOTER_FLAGS);
      const { user } = renderMenu();

      await user.click(await screen.findByRole('button', { name: 'Learn' }));

      expect(await screen.findByRole('menuitem', { name: 'Documentation' })).toBeInTheDocument();
      expect(screen.queryByRole('menuitem', { name: 'Interactive Learning' })).not.toBeInTheDocument();
      expect(screen.queryByRole('menuitem', { name: 'My Learning' })).not.toBeInTheDocument();
      expect(screen.queryByRole('menuitem', { name: 'Knowledge Base' })).not.toBeInTheDocument();
    });
  });

  it('moves the Knowledge Base out of the navigation list', async () => {
    const tree = [...customisableNavTree, knowledgeBase];
    setTestFlags(FOOTER_FLAGS);
    const { unmount } = renderMenu(tree);
    await screen.findByRole('button', { name: 'Learn' });
    expect(screen.queryByRole('link', { name: 'Knowledge Base' })).not.toBeInTheDocument();
    unmount();

    setTestFlags({});
    renderMenu(tree);
    expect(await screen.findByRole('link', { name: 'Knowledge Base' })).toBeInTheDocument();
  });

  describe('with several organizations', () => {
    const orgs = [
      { orgId: 1, name: 'Main Org.', role: OrgRole.Admin },
      { orgId: 2, name: 'Second org', role: OrgRole.Viewer },
    ];
    const switchOrganization = jest.fn();

    beforeEach(() => {
      jest.mocked(useOrganizations).mockReturnValue({ orgs, switchOrganization });
      setTestFlags(FOOTER_FLAGS);
    });

    it('lists them in a submenu of the profile menu, switching to the one picked', async () => {
      const { user } = renderMenu();

      await user.click(await screen.findByRole('button', { name: /^profile/i }));
      // Opened from the keyboard: moving a pointer into a submenu closes it in jsdom
      (await screen.findByRole('menuitem', { name: /switch organization/i })).focus();
      await user.keyboard('{ArrowRight}');
      await user.click(await screen.findByRole('menuitem', { name: /second org/i }));

      expect(switchOrganization).toHaveBeenCalledWith(orgs[1]);
    });

    it('offers the switch as its own row when there is no profile menu', async () => {
      const { user } = renderMenu(customisableNavTree, {}, false);

      await user.click(await screen.findByRole('button', { name: /switch organization/i }));
      await user.click(await screen.findByRole('menuitem', { name: /second org/i }));

      expect(switchOrganization).toHaveBeenCalledWith(orgs[1]);
    });

    it('names the current organization under the user in the menu header', async () => {
      contextSrv.user.orgId = 2;
      const { user } = renderMenu();

      await user.click(await screen.findByRole('button', { name: /^profile/i }));

      expect(await screen.findByText('Second org')).toBeInTheDocument();
    });
  });
});
