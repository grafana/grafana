import { useLocation } from 'react-router-dom-v5-compat';
import { render, screen, waitFor } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import { mockComboboxRect } from '@grafana/test-utils';
import { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';

import { arrangeKnowledgeGraphStack, mockOwnership } from '../knowledgeGraph/mockKnowledgeGraphApi';

import { ViewedTeamPicker } from './ViewedTeamPicker';
import { TeamScopeProvider, useResolveTeamScope } from './teamScope';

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

/**
 * The picker as the homepage holds it: under the team scope the page resolves. The outputs show
 * that scope and the query of the page's link, which the picker changes.
 */
function Homepage() {
  const teamScope = useResolveTeamScope();
  const { search } = useLocation();
  return (
    <TeamScopeProvider value={teamScope}>
      <ViewedTeamPicker />
      <output aria-label="Team scope">{teamScope.status}</output>
      <output aria-label="Link query">{search}</output>
    </TeamScopeProvider>
  );
}

function renderHomepage(url = '/') {
  return render(<Homepage />, { historyOptions: { initialEntries: [url] } });
}

// The Combobox virtualizes its options: without element rects it measures no height in jsdom and renders none.
beforeAll(() => {
  mockComboboxRect();
});

beforeEach(() => {
  arrangeKnowledgeGraphStack();
  jest.replaceProperty(contextSrv, 'isSignedIn', true);
  mockOwnership({ groups: { 'app-platform': { displayName: 'App Platform' }, 'loki-team': {} } });
});

afterEach(() => {
  jest.restoreAllMocks();
});

describe('ViewedTeamPicker', () => {
  it('renders nothing on a stack without a Knowledge Graph', async () => {
    arrangeKnowledgeGraphStack([]);

    renderHomepage();

    await waitFor(() => expect(screen.getByRole('status', { name: 'Team scope' })).toHaveTextContent('off'));
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
  });

  it("views the homepage as the user's own teams until a team is picked, then as that team", async () => {
    const { user } = renderHomepage();
    const picker = await screen.findByRole('combobox', PICKER);
    expect(picker).toHaveValue('Your teams');

    await user.click(picker);
    await user.click(await screen.findByRole('option', { name: 'loki-team' }));

    expect(screen.getByRole('status', { name: 'Link query' })).toHaveTextContent('?team=loki-team');
    expect(picker).toHaveValue('loki-team');
  });

  it("shows the team a link names, and goes back to the user's own teams", async () => {
    const { user } = renderHomepage('/?team=loki-team');
    const picker = await screen.findByRole('combobox', PICKER);
    expect(picker).toHaveValue('loki-team');

    await user.click(picker);
    await user.click(await screen.findByRole('option', { name: 'Your teams' }));

    expect(screen.getByRole('status', { name: 'Link query' })).toBeEmptyDOMElement();
    expect(picker).toHaveValue('Your teams');
  });

  it('finds a team by what the graph shows it as', async () => {
    const { user } = renderHomepage();
    const picker = await screen.findByRole('combobox', PICKER);

    await user.click(picker);
    await user.keyboard('app plat');

    expect(await screen.findByRole('option', { name: /app-platform/ })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'loki-team' })).not.toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'Your teams' })).not.toBeInTheDocument();
  });
});
