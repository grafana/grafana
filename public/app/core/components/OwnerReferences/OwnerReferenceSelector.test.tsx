import { HttpResponse, http } from 'msw';
import { act, render, screen, waitFor, within } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { mockComboboxRect } from '@grafana/test-utils';
import { setupMockServer } from '@grafana/test-utils/server';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { backendSrv } from '../../services/backend_srv';

import { OwnerReferenceSelector } from './OwnerReferenceSelector';

setBackendSrv(backendSrv);
const server = setupMockServer();
mockComboboxRect();

describe.each([
  { name: 'IAM path', flags: { [FlagKeys.KubernetesTeamsApi]: true } },
  { name: 'legacy path', flags: { [FlagKeys.KubernetesTeamsApi]: false } },
])('OwnerReferenceSelector ($name)', ({ flags }) => {
  beforeEach(() => {
    setTestFlags(flags);
  });

  afterEach(async () => {
    await act(async () => {
      setTestFlags({});
    });
  });

  it('shows load error but keeps selector interactive', async () => {
    const { getByRole, findByText } = render(
      <OwnerReferenceSelector onChange={jest.fn()} defaultTeamUid="team-non-existent" />
    );

    expect(getByRole('combobox')).toBeInTheDocument();
    expect(await findByText('Could not load team details')).toBeInTheDocument();
  });

  it('shows retrieved teams in the select and allows selecting a team', async () => {
    const onChange = jest.fn();
    const { user } = render(<OwnerReferenceSelector onChange={onChange} />);

    const combobox = screen.getByRole('combobox');
    await user.click(combobox);
    await user.type(combobox, 'Test');

    // Opening the dropdown searches with an empty query and typing starts another one. Combobox
    // replaces its option elements whenever a result renders, so the click can land on a detached
    // node; query the option and click it again until the handler observes the selection.
    await waitFor(async () => {
      await user.click(screen.getByRole('option', { name: 'Test Team' }));
      expect(onChange).toHaveBeenCalledWith(
        expect.objectContaining({
          apiVersion: 'iam.grafana.app/v0alpha1',
          kind: 'Team',
          name: expect.any(String),
          uid: expect.any(String),
        })
      );
    });
  });

  it('allows clearing an already selected owner team and saving null owner reference', async () => {
    const onChange = jest.fn();
    const { user } = render(<OwnerReferenceSelector onChange={onChange} defaultTeamUid="team-a" />);
    const combobox = screen.getByRole('combobox');

    await waitFor(() => expect(combobox).toHaveValue('Team A'));

    const selectorContainer = combobox.closest('div');
    expect(selectorContainer).not.toBeNull();
    await user.click(within(selectorContainer!).getByTitle('Clear value'));

    expect(onChange).toHaveBeenCalledWith(null);
  });

  it('remains interactive when no teams exist', async () => {
    server.use(
      http.get('/apis/iam.grafana.app/v0alpha1/namespaces/:namespace/searchTeams', () => {
        return HttpResponse.json({ totalHits: 0, hits: [] });
      }),
      http.get('/api/teams/search', () => {
        return HttpResponse.json({ totalCount: 0, teams: [], page: 1, perPage: 1000 });
      })
    );

    const { user } = render(<OwnerReferenceSelector onChange={jest.fn()} />);

    const combobox = screen.getByRole('combobox');
    expect(combobox).toBeEnabled();

    await user.click(combobox);
    await user.type(combobox, 'does-not-exist');

    await waitFor(() => expect(screen.queryAllByRole('option')).toHaveLength(0));
  });

  it('searches teams by typed query string', async () => {
    const queries: string[] = [];

    const captureQuery = ({ request }: { request: Request }) => {
      const query = new URL(request.url).searchParams.get('query') ?? '';
      queries.push(query);
    };

    server.use(
      http.get('/apis/iam.grafana.app/v0alpha1/namespaces/:namespace/searchTeams', captureQuery),
      http.get('/api/teams/search', captureQuery)
    );

    const { user } = render(<OwnerReferenceSelector onChange={jest.fn()} />);
    const combobox = screen.getByRole('combobox');

    await user.click(combobox);
    await user.type(combobox, 'm A');

    expect(await screen.findByRole('option', { name: 'Team A' })).toBeInTheDocument();
    await waitFor(() => expect(queries).toContain('m A'));
  });
});
