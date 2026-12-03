import { type UserEvent } from '@testing-library/user-event';
import { act, render, screen, waitFor, within } from 'test/test-utils';

import { store } from '@grafana/data';
import { mockComboboxRect } from '@grafana/test-utils';

import { ctaClicked, solutionFilterChanged } from '../analytics/main';
import { fetchKubernetesLabelValues, ownedKubernetesScope } from '../solutions/kubernetesFilter';
import { solutionFilterStorageKey } from '../solutions/solutionFilter';
import { deferred, stubDatasource } from '../solutions/test-utils';

import { KubernetesFilterActions } from './KubernetesFilterActions';

jest.mock('../analytics/main', () => ({ ctaClicked: jest.fn(), solutionFilterChanged: jest.fn() }));

jest.mock('../solutions/kubernetesFilter', () => ({
  ...jest.requireActual('../solutions/kubernetesFilter'),
  fetchKubernetesLabelValues: jest.fn(),
  ownedKubernetesScope: jest.fn(),
}));

const mockFetchLabelValues = jest.mocked(fetchKubernetesLabelValues);
const mockOwnedScope = jest.mocked(ownedKubernetesScope);
const mockCtaClicked = jest.mocked(ctaClicked);
const mockFilterChanged = jest.mocked(solutionFilterChanged);

// The comboboxes virtualize their options; without mocked element rects the virtualizer measures 0
// height in jsdom and renders no options.
mockComboboxRect();

const OPEN_GEAR = { name: 'Filter by cluster, namespace, or node' };
const GEAR_OPENED = { surface: 'overview', action: 'open_solution_filter', placement: 'card', solution: 'kubernetes' };

beforeEach(() => {
  window.localStorage.clear();
  mockFetchLabelValues.mockReset();
  mockFetchLabelValues.mockImplementation(async (_uid, key) => (key === 'cluster' ? ['prod', 'staging'] : []));
  mockOwnedScope.mockReset();
  mockOwnedScope.mockResolvedValue(null);
  mockCtaClicked.mockClear();
  mockFilterChanged.mockClear();
});

afterEach(() => jest.restoreAllMocks());

async function pickCluster(dialog: HTMLElement, user: UserEvent, cluster: string) {
  const combobox = within(dialog).getByRole('combobox', { name: 'Cluster' });
  await waitFor(() => expect(combobox).toBeEnabled());
  await user.click(combobox);
  await user.click(await screen.findByRole('option', { name: cluster }));
}

describe('KubernetesFilterActions', () => {
  it('saves a cluster and a custom namespace picked in the dialog, highlights the gear and reports the dimensions', async () => {
    const clusters = deferred<string[]>();
    mockFetchLabelValues.mockImplementation((_uid, key) =>
      key === 'cluster' ? clusters.promise : Promise.resolve([])
    );
    const { user } = render(<KubernetesFilterActions datasource={stubDatasource} />);

    await user.click(screen.getByRole('button', OPEN_GEAR));
    const dialog = await screen.findByRole('dialog', { name: 'Filter Kubernetes Monitoring' });
    // Values still loading, nothing selected, nothing stored: the select waits, Save and Clear do not apply.
    expect(within(dialog).getByRole('combobox', { name: 'Cluster' })).toBeDisabled();
    expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(within(dialog).queryByRole('button', { name: 'Clear filters' })).not.toBeInTheDocument();

    await act(async () => clusters.resolve(['prod']));
    await pickCluster(dialog, user, 'prod');
    // The namespace and node lists follow the drafted cluster.
    await waitFor(() => expect(mockFetchLabelValues).toHaveBeenCalledWith('prometheus', 'namespace', 'prod'));

    const namespaces = within(dialog).getByRole('combobox', { name: 'Namespaces' });
    await waitFor(() => expect(namespaces).toBeEnabled());
    await user.type(namespaces, 'team/a');
    await user.click(await screen.findByRole('option', { name: /team\/a/ }));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(JSON.parse(window.localStorage.getItem(solutionFilterStorageKey('kubernetes')) ?? '')).toEqual({
      datasourceUid: 'prometheus',
      datasourceName: 'Prometheus',
      cluster: 'prod',
      namespaces: ['team/a'],
      nodes: [],
    });
    expect(
      screen.getByRole('button', { name: 'Edit filters (Cluster: prod · Namespaces: team/a)' })
    ).toBeInTheDocument();
    // Dimension names only; the cluster and namespace values never leave the browser.
    expect(mockCtaClicked).toHaveBeenCalledTimes(1);
    expect(mockCtaClicked).toHaveBeenCalledWith(GEAR_OPENED);
    expect(mockFilterChanged).toHaveBeenCalledTimes(1);
    expect(mockFilterChanged).toHaveBeenCalledWith({
      solution: 'kubernetes',
      change: 'saved',
      customized: 'cluster,namespaces',
    });
  });

  it('reports the gear open but no change when the dialog is cancelled', async () => {
    const { user } = render(<KubernetesFilterActions datasource={stubDatasource} />);

    await user.click(screen.getByRole('button', OPEN_GEAR));
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(window.localStorage.getItem(solutionFilterStorageKey('kubernetes'))).toBeNull();
    expect(mockCtaClicked).toHaveBeenCalledTimes(1);
    expect(mockCtaClicked).toHaveBeenCalledWith(GEAR_OPENED);
    expect(mockFilterChanged).not.toHaveBeenCalled();
  });

  it('shows a filter saved for another datasource as not applied and lets the user clear it', async () => {
    window.localStorage.setItem(
      solutionFilterStorageKey('kubernetes'),
      JSON.stringify({ datasourceUid: 'other', datasourceName: 'Other', cluster: 'prod', namespaces: [], nodes: [] })
    );
    const { user } = render(<KubernetesFilterActions datasource={stubDatasource} />);

    expect(screen.getByText('Filters not applied')).toBeInTheDocument();

    await user.click(screen.getByRole('button', OPEN_GEAR));
    const dialog = await screen.findByRole('dialog');
    // The draft starts from the stored filter so it can be re-saved for this datasource.
    expect(within(dialog).getByRole('combobox', { name: 'Cluster' })).toHaveDisplayValue('prod');

    await user.click(within(dialog).getByRole('button', { name: 'Clear filters' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(window.localStorage.getItem(solutionFilterStorageKey('kubernetes'))).toBeNull();
    expect(screen.queryByText('Filters not applied')).not.toBeInTheDocument();
    expect(mockFilterChanged).toHaveBeenCalledTimes(1);
    expect(mockFilterChanged).toHaveBeenCalledWith({
      solution: 'kubernetes',
      change: 'cleared',
      customized: '',
    });
  });

  it('keeps the dialog and draft and reports nothing when browser storage rejects the write', async () => {
    // jsdom has no quota, so the failure the store surfaces on a full localStorage is simulated.
    jest.spyOn(store, 'setObject').mockImplementation(() => {
      throw new Error('quota');
    });
    const { user } = render(<KubernetesFilterActions datasource={stubDatasource} />);

    await user.click(screen.getByRole('button', OPEN_GEAR));
    const dialog = await screen.findByRole('dialog');
    await pickCluster(dialog, user, 'prod');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));

    expect(await within(dialog).findByText('Could not save to browser storage. Try again.')).toBeInTheDocument();
    expect(within(dialog).getByRole('combobox', { name: 'Cluster' })).toHaveDisplayValue('prod');
    expect(window.localStorage.getItem(solutionFilterStorageKey('kubernetes'))).toBeNull();
    expect(mockFilterChanged).not.toHaveBeenCalled();
  });

  it("scopes an untouched card to the namespaces the user's teams own and starts the dialog from them", async () => {
    mockOwnedScope.mockResolvedValue({ cluster: '', namespaces: ['loki-dev', 'loki-prod'], nodes: [] });
    const { user } = render(<KubernetesFilterActions datasource={stubDatasource} />);

    await user.click(await screen.findByRole('button', { name: "Edit filters (your teams' 2 namespaces)" }));
    const dialog = await screen.findByRole('dialog');
    // The default stays live until the user saves or clears: opening the dialog stores nothing.
    expect(window.localStorage.getItem(solutionFilterStorageKey('kubernetes'))).toBeNull();
    const save = within(dialog).getByRole('button', { name: 'Save' });
    await waitFor(() => expect(save).toBeEnabled());
    await user.click(save);

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(JSON.parse(window.localStorage.getItem(solutionFilterStorageKey('kubernetes')) ?? '')).toEqual({
      datasourceUid: 'prometheus',
      datasourceName: 'Prometheus',
      cluster: '',
      namespaces: ['loki-dev', 'loki-prod'],
      nodes: [],
    });
  });

  it('stores the whole-fleet pick when the owned default is cleared, so the default does not come back', async () => {
    mockOwnedScope.mockResolvedValue({ cluster: '', namespaces: ['loki-dev'], nodes: [] });
    const { user } = render(<KubernetesFilterActions datasource={stubDatasource} />);

    await user.click(await screen.findByRole('button', { name: "Edit filters (your teams' namespace)" }));
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Clear filters' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    // Deleting the key would bring the owned default straight back.
    expect(window.localStorage.getItem(solutionFilterStorageKey('kubernetes'))).toBe('all');
    expect(screen.getByRole('button', OPEN_GEAR)).toBeInTheDocument();
    expect(mockFilterChanged).toHaveBeenCalledTimes(1);
    expect(mockFilterChanged).toHaveBeenCalledWith({ solution: 'kubernetes', change: 'cleared', customized: '' });
  });

  it("returns from a stored filter to the namespaces the user's teams own, and reports the restore", async () => {
    mockOwnedScope.mockResolvedValue({ cluster: '', namespaces: ['loki-dev'], nodes: [] });
    window.localStorage.setItem(
      solutionFilterStorageKey('kubernetes'),
      JSON.stringify({
        datasourceUid: 'prometheus',
        datasourceName: 'Prometheus',
        cluster: 'prod',
        namespaces: [],
        nodes: [],
      })
    );
    const { user } = render(<KubernetesFilterActions datasource={stubDatasource} />);

    await user.click(screen.getByRole('button', { name: 'Edit filters (Cluster: prod)' }));
    await user.click(
      await within(await screen.findByRole('dialog')).findByRole('button', { name: "Use my teams' namespaces" })
    );

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(window.localStorage.getItem(solutionFilterStorageKey('kubernetes'))).toBeNull();
    expect(screen.getByRole('button', { name: "Edit filters (your teams' namespace)" })).toBeInTheDocument();
    expect(mockFilterChanged).toHaveBeenCalledTimes(1);
    expect(mockFilterChanged).toHaveBeenCalledWith({ solution: 'kubernetes', change: 'restored', customized: '' });
  });

  it('offers no way back to an owned default the Knowledge Graph does not report', async () => {
    window.localStorage.setItem(
      solutionFilterStorageKey('kubernetes'),
      JSON.stringify({
        datasourceUid: 'prometheus',
        datasourceName: 'Prometheus',
        cluster: 'prod',
        namespaces: [],
        nodes: [],
      })
    );
    const { user } = render(<KubernetesFilterActions datasource={stubDatasource} />);

    await user.click(screen.getByRole('button', { name: 'Edit filters (Cluster: prod)' }));
    const dialog = await screen.findByRole('dialog');

    expect(within(dialog).getByRole('button', { name: 'Clear filters' })).toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: "Use my teams' namespaces" })).not.toBeInTheDocument();
  });
});
