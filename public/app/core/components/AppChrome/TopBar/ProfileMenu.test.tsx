import { screen } from '@testing-library/react';
import { render } from 'test/test-utils';

import { usePluginComponents } from 'app/features/plugins/extensions/usePluginComponents';

import { ProfileDrawersProvider } from './ProfileDrawers';
import { ProfileMenu } from './ProfileMenu';

jest.mock('app/features/plugins/extensions/usePluginComponents', () => ({
  ...jest.requireActual('app/features/plugins/extensions/usePluginComponents'),
  usePluginComponents: jest.fn(),
}));

const profileNode = { id: 'profile', text: 'Test User', subTitle: 'test.user@example.com', url: '/profile' };

describe('ProfileMenu', () => {
  beforeEach(() => {
    jest.mocked(usePluginComponents).mockReturnValue({ isLoading: false, components: [] });
  });

  it('opens from the trigger it is given', async () => {
    const { user } = render(
      <ProfileDrawersProvider>
        <ProfileMenu profileNode={profileNode} onToggleKioskMode={jest.fn()} placement="right-end">
          <button>Profile</button>
        </ProfileMenu>
      </ProfileDrawersProvider>
    );

    await user.click(screen.getByRole('button', { name: 'Profile' }));

    expect(await screen.findByRole('menuitem', { name: 'Change theme' })).toBeInTheDocument();
    expect(screen.queryByText('Extra item')).not.toBeInTheDocument();
  });

  it('shows the extra items and the detail line it is given', async () => {
    const { user } = render(
      <ProfileDrawersProvider>
        <ProfileMenu
          profileNode={profileNode}
          onToggleKioskMode={jest.fn()}
          placement="right-end"
          detail="Second org"
          menuItems={<div role="menuitem">Extra item</div>}
        >
          <button>Profile</button>
        </ProfileMenu>
      </ProfileDrawersProvider>
    );

    await user.click(screen.getByRole('button', { name: 'Profile' }));

    expect(await screen.findByText('Extra item')).toBeInTheDocument();
    expect(screen.getByText('Second org')).toBeInTheDocument();
  });
});
