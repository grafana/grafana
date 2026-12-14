import { mockToolkitActionCreator } from 'test/core/redux/mocks';
import { act, render, screen } from 'test/test-utils';

import { type NavModel } from '@grafana/data';
import { setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { ModalRoot } from '@grafana/ui';
import { type Organization } from 'app/types/organization';

import { backendSrv } from '../../core/services/backend_srv';

import { OrgDetailsPage, type Props } from './OrgDetailsPage';
import { setOrganizationName } from './state/reducers';

jest.mock('app/core/services/context_srv', () => {
  return {
    contextSrv: {
      ...jest.requireActual('app/core/services/context_srv').contextSrv,
      hasPermission: () => true,
    },
  };
});

const orgSettingsNode = { id: 'org-settings', text: 'Default preferences', url: '/org' };

const setup = (propOverrides?: object, { withNavNode = true } = {}) => {
  setBackendSrv(backendSrv);
  jest.clearAllMocks();
  // needed because SharedPreferences is rendered in the test
  jest.spyOn(backendSrv, 'put');
  jest
    .spyOn(backendSrv, 'get')
    .mockResolvedValue({ timezone: 'UTC', homeDashboardUID: 'home-dashboard', theme: 'dark' });
  jest.spyOn(backendSrv, 'search').mockResolvedValue([]);

  const props: Props = {
    organization: {} as Organization,
    navModel: {
      main: {
        text: 'Configuration',
      },
      node: {
        text: 'Org details',
      },
    } as NavModel,
    loadOrganization: jest.fn(),
    setOrganizationName: mockToolkitActionCreator(setOrganizationName),
    updateOrganization: jest.fn(),
  };
  Object.assign(props, propOverrides);

  return render(
    <>
      <OrgDetailsPage {...props} />
      <ModalRoot />
    </>,
    { preloadedState: { navIndex: withNavNode ? { 'org-settings': orgSettingsNode } : {} } }
  );
};

jest.mock('app/features/dashboard/api/dashboard_api', () => ({
  getDashboardAPI: () => ({
    getDashboardDTO: jest.fn().mockResolvedValue({}),
  }),
}));

describe('Render', () => {
  beforeEach(() => {
    jest.spyOn(console, 'error').mockImplementation(() => {});
  });

  it('should render component', () => {
    expect(() => setup()).not.toThrow();
  });

  it('should render organization and preferences', () => {
    expect(() =>
      setup({
        organization: {
          name: 'Cool org',
          id: 1,
        },
        preferences: {
          homeDashboardUID: 'home-dashboard',
          theme: 'Default',
          timezone: 'Default',
          locale: '',
        },
      })
    ).not.toThrow();
  });

  it('should show a modal when submitting', async () => {
    const { user } = setup({
      organization: {
        name: 'Cool org',
        id: 1,
      },
      preferences: {
        homeDashboardUID: 'home-dashboard',
        theme: 'Default',
        timezone: 'Default',
        locale: '',
      },
    });

    await user.click(screen.getByRole('button', { name: 'Save preferences' }));

    expect(await screen.findByText('Confirm preferences update')).toBeInTheDocument();
  });
});

describe('Dashboards tab', () => {
  beforeEach(() => {
    jest.spyOn(console, 'error').mockImplementation(() => {});
  });

  afterEach(async () => {
    // setTestFlags fires OpenFeature events that update the still-mounted page.
    await act(async () => {
      setTestFlags({});
    });
  });

  it('shows General and Dashboards tabs with the flag on', async () => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: true });
    setup({ organization: { name: 'Cool org', id: 1 } });

    expect(await screen.findByRole('tab', { name: 'General' })).toHaveAttribute('aria-selected', 'true');
    const dashboards = screen.getByRole('tab', { name: 'Dashboards' });
    expect(dashboards).toHaveAttribute('aria-selected', 'false');
    expect(dashboards).toHaveAttribute('href', '/org/dashboards');
  });

  it('shows no tabs without the org-settings nav node', async () => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: true });
    setup({ organization: { name: 'Cool org', id: 1 } }, { withNavNode: false });

    expect(await screen.findByDisplayValue('Cool org')).toBeInTheDocument();
    expect(screen.queryByRole('tab')).not.toBeInTheDocument();
  });

  it('shows no tabs with the flag off', async () => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: false });
    setup({ organization: { name: 'Cool org', id: 1 } });

    expect(await screen.findByDisplayValue('Cool org')).toBeInTheDocument();
    expect(screen.queryByRole('tab')).not.toBeInTheDocument();
  });
});
