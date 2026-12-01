import { render, screen } from 'test/test-utils';

import AdminSettings from './AdminSettings';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: () => ({ get: () => Promise.resolve({ auth: { disable_login_form: 'false' } }) }),
}));

describe('AdminSettings', () => {
  it('titles the page Settings when the menu has no entry for it', async () => {
    render(<AdminSettings />, { preloadedState: { navIndex: {} } });

    expect(await screen.findByRole('heading', { name: 'Settings' })).toBeInTheDocument();
    expect(screen.queryByText('Page not found')).not.toBeInTheDocument();
    expect(await screen.findByText('disable_login_form')).toBeInTheDocument();
  });
});
