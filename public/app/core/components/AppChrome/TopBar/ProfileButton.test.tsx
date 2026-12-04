import { act, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { render } from 'test/test-utils';

import { OrgRole } from '@grafana/data';
import { config } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { contextSrv, RedirectToUrlKey } from 'app/core/services/context_srv';
import { getLoginSectionTitle, rememberLoginSectionTitle } from 'app/core/services/loginSectionTitle';
import { createComponentWithMeta, usePluginComponents } from 'app/features/plugins/extensions/usePluginComponents';

import { useOrganizations } from '../OrganizationSwitcher/useOrganizations';

import { ProfileButton } from './ProfileButton';

jest.mock('../OrganizationSwitcher/useOrganizations', () => ({ useOrganizations: jest.fn() }));

jest.mock('app/features/plugins/extensions/usePluginComponents', () => ({
  ...jest.requireActual('app/features/plugins/extensions/usePluginComponents'),
  usePluginComponents: jest.fn(),
}));

// Mock the news feed to avoid real network requests that can cause flaky
// moment.js deprecation warnings when parsing RSS pubDate values.
jest.mock('app/plugins/panel/news/feed', () => ({
  ...jest.requireActual('app/plugins/panel/news/feed'),
  loadFeed: jest.fn().mockResolvedValue({ items: [] }),
}));

describe('ProfileButton', () => {
  const usePluginComponentsMock = jest.mocked(usePluginComponents);
  const setupGuideMenuComponent = createComponentWithMeta(
    {
      pluginId: 'grafana-setupguide-app',
      title: 'Profile setup action',
      component: () => <div>setupguide-profile-menu-extension</div>,
    },
    'grafana/user/profile/menu/v1'
  );
  const otherPluginMenuComponent = createComponentWithMeta(
    {
      pluginId: 'my-other-plugin',
      title: 'Other profile action',
      component: () => <div>other-profile-menu-extension</div>,
    },
    'grafana/user/profile/menu/v1'
  );
  let mainView: HTMLDivElement;
  let user: ReturnType<typeof userEvent.setup>;
  const defaultProps = {
    profileNode: {
      id: 'profile',
      text: 'Test User',
      url: '/profile',
      children: [],
    },
    onToggleKioskMode: jest.fn(),
  };
  const originalNewsFeedEnabled = config.newsFeedEnabled;
  const originalDisableSignoutMenu = config.auth.disableSignoutMenu;

  beforeEach(() => {
    user = userEvent.setup();
    config.newsFeedEnabled = true;
    config.auth.disableSignoutMenu = false;
    usePluginComponentsMock.mockReturnValue({ isLoading: false, components: [] });
    jest.mocked(useOrganizations).mockReturnValue({ orgs: [], switchOrganization: jest.fn() });

    // Drawer portals into .main-view
    mainView = document.createElement('div');
    mainView.classList.add('main-view');
    document.body.appendChild(mainView);
  });

  afterEach(() => {
    usePluginComponentsMock.mockReset();
    config.newsFeedEnabled = originalNewsFeedEnabled;
    config.auth.disableSignoutMenu = originalDisableSignoutMenu;
    document.body.removeChild(mainView);
  });

  it('forgets the section when signing out', async () => {
    setTestFlags({ [FlagKeys.GrafanaPreserveLoginTabTitle]: true });
    try {
      rememberLoginSectionTitle({ id: 'dashboards/browse', text: 'Secret dashboard' }, '/d/abc/test');
      sessionStorage.setItem(RedirectToUrlKey, encodeURIComponent('/d/abc/test'));
      expect(getLoginSectionTitle()).toBe('Dashboards');
      render(<ProfileButton {...defaultProps} />);
      await user.click(screen.getByRole('button', { name: /profile/i }));
      const signOut = await screen.findByRole('menuitem', { name: /sign out/i });
      signOut.addEventListener('click', (event) => event.preventDefault());
      await user.click(signOut);
      expect(getLoginSectionTitle()).toBeUndefined();
    } finally {
      sessionStorage.clear();
      act(() => setTestFlags({}));
    }
  });

  it('should not render the sign out divider when the sign out menu is disabled', async () => {
    config.auth.disableSignoutMenu = true;

    render(<ProfileButton {...defaultProps} />);

    await user.click(screen.getByRole('button', { name: /profile/i }));

    const menu = await screen.findByRole('menu');
    expect(screen.queryByRole('menuitem', { name: /sign out/i })).not.toBeInTheDocument();
    expect(screen.getAllByRole('menuitem')).toHaveLength(3);
    expect(Array.from(menu.children)).toHaveLength(4);
  });

  it('should return focus to the profile button when the news feed drawer is closed', async () => {
    render(<ProfileButton {...defaultProps} />);

    const profileButton = screen.getByRole('button', { name: /profile/i });

    // Open the dropdown menu and open the news drawer
    await user.click(profileButton);
    const newsMenuItem = await screen.findByRole('menuitem', { name: /latest from the blog/i });
    await user.click(newsMenuItem);
    expect(await screen.findByRole('dialog')).toBeInTheDocument();

    // Close the drawer
    await user.click(screen.getByRole('button', { name: /close/i }));

    // Verify the drawer is closed and focus returned to the profile button
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    });
    expect(profileButton).toHaveFocus();
  });

  it('should render a setupguide profile menu extension component', async () => {
    usePluginComponentsMock.mockReturnValue({ isLoading: false, components: [setupGuideMenuComponent] });

    render(<ProfileButton {...defaultProps} />);

    await user.click(screen.getByRole('button', { name: /profile/i }));
    expect(await screen.findByText('setupguide-profile-menu-extension')).toBeInTheDocument();
  });

  it('should not render non-setupguide profile menu extension components', async () => {
    usePluginComponentsMock.mockReturnValue({ isLoading: false, components: [otherPluginMenuComponent] });

    render(<ProfileButton {...defaultProps} />);

    await user.click(screen.getByRole('button', { name: /profile/i }));
    expect(screen.queryByText('other-profile-menu-extension')).not.toBeInTheDocument();
  });

  describe('with several organizations', () => {
    const orgs = [
      { orgId: 1, name: 'Main Org.', role: OrgRole.Admin },
      { orgId: 2, name: 'Second org', role: OrgRole.Viewer },
    ];
    const switchOrganization = jest.fn();
    const originalOrgId = contextSrv.user.orgId;

    beforeEach(() => {
      switchOrganization.mockReset();
      jest.mocked(useOrganizations).mockReturnValue({ orgs, switchOrganization });
    });

    afterEach(() => {
      contextSrv.user.orgId = originalOrgId;
      act(() => setTestFlags({}));
    });

    it('lists them in a submenu of the profile menu, switching to the one picked', async () => {
      setTestFlags({ [FlagKeys.GrafanaMoveTopNavToMegaMenu]: true });
      render(<ProfileButton {...defaultProps} />);

      await user.click(screen.getByRole('button', { name: /profile/i }));
      // Opened from the keyboard: moving a pointer into a submenu closes it in jsdom
      (await screen.findByRole('menuitem', { name: /switch organization/i })).focus();
      await user.keyboard('{ArrowRight}');
      await user.click(await screen.findByRole('menuitem', { name: /second org/i }));

      expect(switchOrganization).toHaveBeenCalledWith(orgs[1]);
    });

    it('names the current organization under the user in the menu header', async () => {
      setTestFlags({ [FlagKeys.GrafanaMoveTopNavToMegaMenu]: true });
      contextSrv.user.orgId = 2;
      render(<ProfileButton {...defaultProps} />);

      await user.click(screen.getByRole('button', { name: /profile/i }));

      expect(await screen.findByText('Second org')).toBeInTheDocument();
    });

    it('leaves the switching to the mega menu header when the profile is not in the mega menu', async () => {
      render(<ProfileButton {...defaultProps} />);

      await user.click(screen.getByRole('button', { name: /profile/i }));

      await screen.findByRole('menu');
      expect(screen.queryByRole('menuitem', { name: /switch organization/i })).not.toBeInTheDocument();
    });
  });
});
