import { act, render, screen } from 'test/test-utils';

import { getDataSourceInstance, getDataSourceInstanceList, locationService, setBackendSrv } from '@grafana/runtime';
import { mockComboboxRect } from '@grafana/test-utils';
import { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import { ViewedTeamPicker } from './ViewedTeamPicker';
import { knowledgeGraphDatasource, knowledgeGraphInstance, mockOwnership } from './mockKnowledgeGraphApi';
import { resetOwnedScope, teamScopeOn } from './ownedScope';

// The datasource registry is not available under Jest, so the listing and the instance lookup are stubbed.
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
  getDataSourceInstanceList: jest.fn(),
  getDefaultDataSourceInstanceListItem: jest.fn(),
}));

setBackendSrv(backendSrv);
setupMockServer();

const PICKER = { name: 'View the homepage as a team' };

// The Combobox virtualizes its options: without element rects it measures no height in jsdom and renders none.
beforeAll(() => {
  mockComboboxRect();
});

beforeEach(() => {
  resetOwnedScope();
  jest.mocked(getDataSourceInstanceList).mockResolvedValue([knowledgeGraphDatasource]);
  jest.mocked(getDataSourceInstance).mockImplementation(knowledgeGraphInstance);
  jest.replaceProperty(contextSrv, 'isSignedIn', true);
  mockOwnership({ groups: { 'app-platform': { displayName: 'App Platform' }, 'loki-team': {} } });
});

afterEach(() => {
  locationService.push('/');
  jest.restoreAllMocks();
});

describe('ViewedTeamPicker', () => {
  it('renders nothing on a stack without a Knowledge Graph', async () => {
    jest.mocked(getDataSourceInstanceList).mockResolvedValue([]);

    render(<ViewedTeamPicker />);
    // The picker waits for the stack's data sources to be read, so let that settle.
    await act(async () => {
      await teamScopeOn();
    });

    expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
  });

  it("views the homepage as the user's own teams until a team is picked, then as that team", async () => {
    const { user } = render(<ViewedTeamPicker />);
    const picker = await screen.findByRole('combobox', PICKER);
    expect(picker).toHaveValue('Your teams');

    await user.click(picker);
    await user.click(await screen.findByRole('option', { name: 'loki-team' }));

    expect(locationService.getSearchObject()).toEqual({ team: 'loki-team' });
    expect(picker).toHaveValue('loki-team');
  });

  it("shows the team a link names, and goes back to the user's own teams", async () => {
    locationService.push('/?team=loki-team');
    const { user } = render(<ViewedTeamPicker />);
    const picker = await screen.findByRole('combobox', PICKER);
    expect(picker).toHaveValue('loki-team');

    await user.click(picker);
    await user.click(await screen.findByRole('option', { name: 'Your teams' }));

    expect(locationService.getSearchObject()).toEqual({});
    expect(picker).toHaveValue('Your teams');
  });

  it('finds a team by what the graph shows it as', async () => {
    const { user } = render(<ViewedTeamPicker />);
    const picker = await screen.findByRole('combobox', PICKER);

    await user.click(picker);
    await user.keyboard('app plat');

    expect(await screen.findByRole('option', { name: /app-platform/ })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'loki-team' })).not.toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'Your teams' })).not.toBeInTheDocument();
  });
});
