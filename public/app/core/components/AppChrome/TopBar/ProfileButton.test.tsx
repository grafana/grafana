import { act, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { render } from 'test/test-utils';

import { AppEvents } from '@grafana/data';
import { config } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { appEvents } from 'app/core/app_events';
import { RedirectToUrlKey } from 'app/core/services/context_srv';
import { getFaroSessionId } from 'app/core/services/echo/backends/grafana-javascript-agent/faroSessionId';
import { getLoginSectionTitle, rememberLoginSectionTitle } from 'app/core/services/loginSectionTitle';
import { createComponentWithMeta, usePluginComponents } from 'app/features/plugins/extensions/usePluginComponents';

import { ProfileButton } from './ProfileButton';

jest.mock('app/features/plugins/extensions/usePluginComponents', () => ({
  ...jest.requireActual('app/features/plugins/extensions/usePluginComponents'),
  usePluginComponents: jest.fn(),
}));

jest.mock('app/core/services/echo/backends/grafana-javascript-agent/faroSessionId', () => ({
  getFaroSessionId: jest.fn(),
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

    // Drawer portals into .main-view
    mainView = document.createElement('div');
    mainView.classList.add('main-view');
    document.body.appendChild(mainView);
  });

  afterEach(() => {
    usePluginComponentsMock.mockReset();
    jest.mocked(getFaroSessionId).mockReset();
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

  describe('copy support ID', () => {
    afterEach(() => {
      jest.restoreAllMocks();
    });

    it('copies the current Faro session ID to the clipboard', async () => {
      jest.mocked(getFaroSessionId).mockReturnValue('abc123XYZ0');
      const emitSpy = jest.spyOn(appEvents, 'emit');

      render(<ProfileButton {...defaultProps} />);
      await user.click(screen.getByRole('button', { name: /profile/i }));
      await user.click(await screen.findByRole('menuitem', { name: /copy support id/i }));

      await expect(navigator.clipboard.readText()).resolves.toBe('abc123XYZ0');
      expect(emitSpy).toHaveBeenCalledWith(AppEvents.alertSuccess, ['Support ID copied to clipboard']);
    });

    it('shows an error when the clipboard write fails', async () => {
      jest.mocked(getFaroSessionId).mockReturnValue('abc123XYZ0');
      const emitSpy = jest.spyOn(appEvents, 'emit');

      render(<ProfileButton {...defaultProps} />);
      await user.click(screen.getByRole('button', { name: /profile/i }));
      const menuItem = await screen.findByRole('menuitem', { name: /copy support id/i });
      jest.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'));
      await user.click(menuItem);

      await waitFor(() => expect(emitSpy).toHaveBeenCalledWith(AppEvents.alertError, ['Could not copy support ID']));
    });

    it('reads the session ID each time the menu opens', async () => {
      jest.mocked(getFaroSessionId).mockReturnValueOnce('first-session').mockReturnValue('second-session');

      render(<ProfileButton {...defaultProps} />);
      const profileButton = screen.getByRole('button', { name: /profile/i });
      await user.click(profileButton);
      await screen.findByRole('menuitem', { name: /copy support id/i });
      await user.keyboard('{Escape}');
      await user.click(profileButton);
      await user.click(await screen.findByRole('menuitem', { name: /copy support id/i }));

      await expect(navigator.clipboard.readText()).resolves.toBe('second-session');
    });

    it('is hidden when there is no Faro session', async () => {
      jest.mocked(getFaroSessionId).mockReturnValue(undefined);

      render(<ProfileButton {...defaultProps} />);
      await user.click(screen.getByRole('button', { name: /profile/i }));

      await screen.findByRole('menu');
      expect(screen.queryByRole('menuitem', { name: /copy support id/i })).not.toBeInTheDocument();
    });

    it('is shown when the sign out menu is disabled', async () => {
      config.auth.disableSignoutMenu = true;
      jest.mocked(getFaroSessionId).mockReturnValue('abc123XYZ0');

      render(<ProfileButton {...defaultProps} />);
      await user.click(screen.getByRole('button', { name: /profile/i }));

      expect(await screen.findByRole('menuitem', { name: /copy support id/i })).toBeInTheDocument();
    });
  });
});
