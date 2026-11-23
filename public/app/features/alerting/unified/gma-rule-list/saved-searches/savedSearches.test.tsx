import { act, render, screen, userEvent, waitFor, within } from 'test/test-utils';
import { byPlaceholderText, byRole } from 'testing-library-selector';

import { locationService } from '@grafana/runtime';
import { UserStorage } from '@grafana/runtime/internal';

import { type SavedSearch } from '../../components/saved-searches/savedSearchesSchema';
import { setupMswServer } from '../../mockApi';
import { setupDataSources } from '../../testSetup/datasources';
import { mockDataSource } from '../../testSetup/mockDataSource';
import AlertRulesPage from '../alert-rules/AlertRulesPage';
import { alertRuleFactory, folderFactory } from '../mocks/factories';
import { setupRuleListBackend } from '../mocks/ruleListBackend';
import RecordingRulesPage from '../recording-rules/RecordingRulesPage';
import { type RuleKind } from '../shared/ruleKind';

setupMswServer();

const ui = {
  searchInput: byRole('textbox', { name: 'Search' }),
  savedSearchesButton: byRole('button', { name: 'Saved searches' }),
  saveCurrentSearch: byRole('button', { name: /save current search/i }),
  saveNameInput: byPlaceholderText(/enter a name/i),
  saveConfirm: byRole('button', { name: /^save$/i }),
  savedSearchesList: byRole('list', { name: 'Saved searches list' }),
};

const FOLDERS = [folderFactory.build({ metadata: { name: 'folder-1' }, spec: { title: 'Team Alerts' } })];

function setupBackend() {
  setupRuleListBackend({
    folders: FOLDERS,
    alertRules: [
      alertRuleFactory.inFolder('folder-1').build({ spec: { title: 'CPU high load' } }),
      alertRuleFactory.inFolder('folder-1').build({ spec: { title: 'Disk full' } }),
    ],
  });
}

// Spelled out rather than imported: renaming a key would orphan every search users have saved under it.
const STORAGE_KEYS: Record<RuleKind, string> = {
  alert: 'alertRulesSavedSearches',
  recording: 'recordingRulesSavedSearches',
};

function saveCollection(kind: RuleKind, searches: SavedSearch[]) {
  return new UserStorage('alerting').setItem(STORAGE_KEYS[kind], JSON.stringify(searches));
}

function saveOldSearches(searches: SavedSearch[]) {
  return new UserStorage('alerting').setItem('savedSearches', JSON.stringify(searches));
}

function searchParam() {
  return new URLSearchParams(locationService.getLocation().search).get('search');
}

function renderAlertRules(url: string) {
  return render(<AlertRulesPage />, { historyOptions: { initialEntries: [url] } });
}

describe('GMA rule list saved searches', () => {
  beforeEach(() => {
    localStorage.clear();
    setupBackend();
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('applies the default saved search when the page opens without a search parameter', async () => {
    await saveCollection('alert', [{ id: '1', name: 'Busy CPUs', query: 'cpu', isDefault: true }]);

    renderAlertRules('/?view=list');

    expect(await ui.searchInput.find()).toHaveValue('cpu');
    expect(searchParam()).toBe('cpu');
    expect(screen.getByText('Busy CPUs (default)')).toBeInTheDocument();
  });

  it('leaves the URL alone when the user navigates away while the default loads', async () => {
    const stored = JSON.stringify([{ id: '1', name: 'Busy CPUs', query: 'cpu', isDefault: true }]);
    let releaseStorage = () => {};
    jest
      .spyOn(UserStorage.prototype, 'getItem')
      .mockImplementation(() => new Promise((resolve) => (releaseStorage = () => resolve(stored))));
    renderAlertRules('/?view=list');

    act(() => locationService.push('/alerting/rules/recording?view=list'));
    await act(async () => releaseStorage());

    expect(locationService.getLocation().pathname).toBe('/alerting/rules/recording');
    expect(searchParam()).toBeNull();
  });

  it('lists the rules unfiltered when the saved searches cannot be loaded', async () => {
    jest.spyOn(UserStorage.prototype, 'getItem').mockRejectedValue(new Error('storage unavailable'));

    renderAlertRules('/?view=list');

    expect(await screen.findByRole('link', { name: 'CPU high load' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Disk full' })).toBeInTheDocument();
    expect(ui.searchInput.get()).toHaveValue('');
  });

  it('keeps an empty search parameter unfiltered instead of applying the default', async () => {
    await saveCollection('alert', [{ id: '1', name: 'Busy CPUs', query: 'cpu', isDefault: true }]);

    renderAlertRules('/?view=list&search=');

    expect(await ui.searchInput.find()).toHaveValue('');
    expect(searchParam()).toBe('');
    expect(screen.queryByText('Busy CPUs (default)')).not.toBeInTheDocument();
  });

  it('keeps the query from the URL instead of applying the default', async () => {
    await saveCollection('alert', [{ id: '1', name: 'Busy CPUs', query: 'cpu', isDefault: true }]);

    renderAlertRules('/?view=list&search=disk');

    expect(await ui.searchInput.find()).toHaveValue('disk');
    expect(searchParam()).toBe('disk');
    expect(screen.queryByText('Busy CPUs (default)')).not.toBeInTheDocument();
  });

  it('applies a saved search from the menu and names it until the query changes', async () => {
    await saveCollection('alert', [{ id: '1', name: 'Full disks', query: 'disk', isDefault: false }]);
    const { user } = renderAlertRules('/?view=list');
    await screen.findByRole('link', { name: 'CPU high load' });

    await user.click(ui.savedSearchesButton.get());
    await user.click(await screen.findByRole('link', { name: 'Full disks' }));

    await waitFor(() => expect(screen.queryByRole('link', { name: 'CPU high load' })).not.toBeInTheDocument());
    expect(await screen.findByRole('link', { name: 'Disk full' })).toBeInTheDocument();
    expect(screen.getByText('Full disks')).toBeInTheDocument();
    expect(ui.searchInput.get()).toHaveValue('disk');

    await user.type(ui.searchInput.get(), ' full{Enter}');

    await waitFor(() => expect(searchParam()).toBe('disk full'));
    expect(screen.queryByText('Full disks')).not.toBeInTheDocument();
  });

  it('keeps the view and adds one history entry when a saved search is applied', async () => {
    await saveCollection('alert', [{ id: '1', name: 'Full disks', query: 'disk', isDefault: false }]);
    const { user } = renderAlertRules('/?view=list&search=cpu');

    await user.click(await ui.savedSearchesButton.find());
    await user.click(await screen.findByRole('link', { name: 'Full disks' }));

    await waitFor(() => expect(searchParam()).toBe('disk'));
    expect(new URLSearchParams(locationService.getLocation().search).get('view')).toBe('list');

    act(() => locationService.getHistory().goBack());

    await waitFor(() => expect(searchParam()).toBe('cpu'));
  });

  it('names a saved search when a typed query reads the same, whatever the token order', async () => {
    await saveCollection('alert', [
      { id: '1', name: 'Team API', query: 'label:team=api label:env=prod plugins:hide', isDefault: false },
    ]);
    const { user } = renderAlertRules('/?view=list&search=');

    await user.type(await ui.searchInput.find(), 'plugins:hide label:env=prod label:team=api{Enter}');

    expect(await screen.findByText('Team API')).toBeInTheDocument();
  });

  it('keeps the Alert and Recording collections apart', async () => {
    const { user, unmount } = renderAlertRules('/?view=list&search=cpu');

    await user.click(await ui.savedSearchesButton.find());
    await user.click(await ui.saveCurrentSearch.find());
    await user.type(await ui.saveNameInput.find(), 'CPU alerts');
    await user.click(ui.saveConfirm.get());

    expect(await within(ui.savedSearchesList.get()).findByRole('link', { name: 'CPU alerts' })).toBeInTheDocument();
    unmount();

    const view = render(<RecordingRulesPage />, { historyOptions: { initialEntries: ['/?view=list'] } });
    await view.user.click(await ui.savedSearchesButton.find());

    expect(await screen.findByText(/no saved searches yet/i)).toBeInTheDocument();
  });

  it("applies the Recording rules page's own default, not the Alert rules one", async () => {
    await saveCollection('alert', [{ id: '1', name: 'Busy CPUs', query: 'cpu', isDefault: true }]);
    await saveCollection('recording', [{ id: '2', name: 'Disk ratios', query: 'disk', isDefault: true }]);

    render(<RecordingRulesPage />, { historyOptions: { initialEntries: ['/?view=list'] } });

    expect(await ui.searchInput.find()).toHaveValue('disk');
    expect(searchParam()).toBe('disk');
    expect(screen.getByText('Disk ratios (default)')).toBeInTheDocument();
  });
});

describe('GMA rule list saved searches copied from the old rule list', () => {
  const OLD_SEARCHES: SavedSearch[] = [
    { id: 'a', name: 'Busy CPUs', query: 'namespace:"Team Alerts" state:inactive cpu', isDefault: true },
    { id: 'b', name: 'Ratios', query: 'type:recording state:firing ratio', isDefault: false },
  ];

  beforeEach(() => {
    localStorage.clear();
    setupBackend();
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  async function savedSearchNames() {
    await userEvent.click(await ui.savedSearchesButton.find());
    const list = await ui.savedSearchesList.find();
    return within(list)
      .getAllByRole('link')
      .map((link) => link.textContent);
  }

  it('copies each search to its page, converted, and applies the copied default', async () => {
    await saveOldSearches(OLD_SEARCHES);

    const { unmount } = renderAlertRules('/?view=list');

    expect(await ui.searchInput.find()).toHaveValue('folder:"Team Alerts" state:normal cpu');
    expect(screen.getByText('Busy CPUs (default)')).toBeInTheDocument();
    expect(await savedSearchNames()).toEqual(['Busy CPUs']);
    unmount();

    render(<RecordingRulesPage />, { historyOptions: { initialEntries: ['/?view=list'] } });

    expect(await ui.searchInput.find()).toHaveValue('');
    expect(await savedSearchNames()).toEqual(['Ratios']);
  });

  it('replaces data-source names with their UIDs', async () => {
    setupDataSources(mockDataSource({ name: 'Prometheus', uid: 'prom-uid' }));
    await saveOldSearches([{ id: 'a', name: 'Prometheus rules', query: 'datasource:Prometheus', isDefault: true }]);

    renderAlertRules('/?view=list');

    expect(await ui.searchInput.find()).toHaveValue('datasource:prom-uid');
  });

  it("leaves the old rule list's collection unchanged", async () => {
    await saveOldSearches(OLD_SEARCHES);

    renderAlertRules('/?view=list');
    await ui.searchInput.find();

    expect(JSON.parse((await new UserStorage('alerting').getItem('savedSearches')) ?? '')).toEqual(OLD_SEARCHES);
  });

  it('keeps a default set on the new page', async () => {
    await saveOldSearches(OLD_SEARCHES);
    await saveCollection('alert', [{ id: 'n', name: 'Full disks', query: 'disk', isDefault: true }]);

    renderAlertRules('/?view=list');

    expect(await ui.searchInput.find()).toHaveValue('disk');
    expect(screen.getByText('Full disks (default)')).toBeInTheDocument();
    expect(await savedSearchNames()).toEqual(['Full disks', 'Busy CPUs']);
  });

  it('copies only once, so a deleted copy does not come back', async () => {
    await saveOldSearches(OLD_SEARCHES);
    const { unmount } = renderAlertRules('/?view=list');
    await ui.searchInput.find();
    unmount();

    await saveCollection('alert', []);
    renderAlertRules('/?view=list&search=');

    await userEvent.click(await ui.savedSearchesButton.find());
    expect(await screen.findByText(/no saved searches yet/i)).toBeInTheDocument();
  });

  it('adds no duplicate when a copy is retried after its marker failed to save', async () => {
    await saveOldSearches(OLD_SEARCHES);
    await saveCollection('alert', [{ ...OLD_SEARCHES[0], query: 'folder:"Team Alerts" state:normal cpu' }]);

    renderAlertRules('/?view=list');

    expect(await savedSearchNames()).toEqual(['Busy CPUs']);
  });
});
