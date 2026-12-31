import { act, render, screen, userEvent, waitFor, within } from 'test/test-utils';
import { byPlaceholderText, byRole } from 'testing-library-selector';

import { locationService } from '@grafana/runtime';
import { UserStorage } from '@grafana/runtime/internal';

import { type SavedSearch } from '../../components/saved-searches/savedSearchesSchema';
import { setupMswServer } from '../../mockApi';
import AlertRulesPage from '../alert-rules/AlertRulesPage';
import { alertRuleFactory, folderFactory } from '../mocks/factories';
import { dismissWelcomeScreen } from '../mocks/handlers';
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

// Spelled out rather than imported: renaming a key would orphan every search users have saved under it.
const STORAGE_KEYS: Record<RuleKind | 'legacy', string> = {
  alert: 'alertRulesSavedSearches',
  recording: 'recordingRulesSavedSearches',
  legacy: 'savedSearches',
};

const BUSY_CPUS: SavedSearch = { id: 'cpu', name: 'Busy CPUs', query: 'cpu', isDefault: true };
const FULL_DISKS: SavedSearch = { id: 'disk', name: 'Full disks', query: 'disk', isDefault: false };

function saveCollection(collection: RuleKind | 'legacy', searches: SavedSearch[]) {
  return new UserStorage('alerting').setItem(STORAGE_KEYS[collection], JSON.stringify(searches));
}

function searchParam() {
  return new URLSearchParams(locationService.getLocation().search).get('search');
}

function renderPage(kind: RuleKind, url: string) {
  const Page = kind === 'alert' ? AlertRulesPage : RecordingRulesPage;
  return render(<Page />, { historyOptions: { initialEntries: [url] } });
}

async function savedSearchNames() {
  await userEvent.click(await ui.savedSearchesButton.find());
  const list = await ui.savedSearchesList.find();
  return within(list)
    .getAllByRole('link')
    .map((link) => link.textContent);
}

beforeEach(() => {
  localStorage.clear();
  dismissWelcomeScreen();
  setupRuleListBackend({
    folders: [folderFactory.build({ metadata: { name: 'folder-1' }, spec: { title: 'Team Alerts' } })],
    alertRules: [
      alertRuleFactory.inFolder('folder-1').build({ spec: { title: 'CPU high load' } }),
      alertRuleFactory.inFolder('folder-1').build({ spec: { title: 'Disk full' } }),
    ],
  });
});

afterEach(() => {
  jest.restoreAllMocks();
});

describe('GMA rule list saved searches', () => {
  it("applies the page's own default search when the URL has no search", async () => {
    await saveCollection('alert', [BUSY_CPUS]);
    await saveCollection('recording', [{ ...FULL_DISKS, isDefault: true }]);

    const { unmount } = renderPage('alert', '/?view=list');

    expect(await ui.searchInput.find()).toHaveValue('cpu');
    expect(searchParam()).toBe('cpu');
    expect(screen.getByText('Busy CPUs (default)')).toBeInTheDocument();
    unmount();

    renderPage('recording', '/?view=list');

    expect(await ui.searchInput.find()).toHaveValue('disk');
    expect(screen.getByText('Full disks (default)')).toBeInTheDocument();
  });

  it.each([
    ['an empty search parameter', '/?view=list&search=', ''],
    ['the query from the URL', '/?view=list&search=disk', 'disk'],
  ])('keeps %s instead of applying the default', async (_, url, query) => {
    await saveCollection('alert', [BUSY_CPUS]);

    renderPage('alert', url);

    expect(await ui.searchInput.find()).toHaveValue(query);
    expect(searchParam()).toBe(query);
    expect(screen.queryByText('Busy CPUs (default)')).not.toBeInTheDocument();
  });

  it('applies a saved search from the menu, and Back restores the previous query', async () => {
    await saveCollection('alert', [FULL_DISKS]);
    const { user } = renderPage('alert', '/?view=list&search=cpu');

    await user.click(await ui.savedSearchesButton.find());
    await user.click(await screen.findByRole('link', { name: 'Full disks' }));

    await waitFor(() => expect(screen.queryByRole('link', { name: 'CPU high load' })).not.toBeInTheDocument());
    expect(await screen.findByRole('link', { name: 'Disk full' })).toBeInTheDocument();
    expect(ui.searchInput.get()).toHaveValue('disk');
    expect(screen.getByText('Full disks')).toBeInTheDocument();
    expect(new URLSearchParams(locationService.getLocation().search).get('view')).toBe('list');

    act(() => locationService.getHistory().goBack());

    await waitFor(() => expect(ui.searchInput.get()).toHaveValue('cpu'));
    expect(screen.queryByText('Full disks')).not.toBeInTheDocument();
  });

  it('shows the saved search name for a typed query with the same filters in another order', async () => {
    await saveCollection('alert', [
      { id: 'api', name: 'Team API', query: 'label:team=api label:env=prod plugins:hide', isDefault: false },
    ]);
    const { user } = renderPage('alert', '/?view=list&search=');

    await user.type(await ui.searchInput.find(), 'plugins:hide label:env=prod label:team=api{Enter}');

    expect(await screen.findByText('Team API')).toBeInTheDocument();
  });

  it('lists a saved search only on the page it was saved on', async () => {
    const { user, unmount } = renderPage('alert', '/?view=list&search=cpu');

    await user.click(await ui.savedSearchesButton.find());
    await user.click(await ui.saveCurrentSearch.find());
    await user.type(await ui.saveNameInput.find(), 'CPU alerts');
    await user.click(ui.saveConfirm.get());

    expect(await within(ui.savedSearchesList.get()).findByRole('link', { name: 'CPU alerts' })).toBeInTheDocument();
    unmount();

    renderPage('recording', '/?view=list');
    await userEvent.click(await ui.savedSearchesButton.find());

    expect(await screen.findByText(/no saved searches yet/i)).toBeInTheDocument();
  });

  it('lists the rules unfiltered when the saved searches cannot be loaded', async () => {
    jest.spyOn(UserStorage.prototype, 'getItem').mockRejectedValue(new Error('storage unavailable'));

    renderPage('alert', '/?view=list');

    expect(await screen.findByRole('link', { name: 'CPU high load' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Disk full' })).toBeInTheDocument();
    expect(ui.searchInput.get()).toHaveValue('');
  });

  it('does not apply the default after the user navigates away', async () => {
    await saveCollection('alert', [BUSY_CPUS]);
    let releaseStorage = () => {};
    const storageReady = new Promise<void>((resolve) => (releaseStorage = resolve));
    const getItem = UserStorage.prototype.getItem;
    jest.spyOn(UserStorage.prototype, 'getItem').mockImplementation(async function (this: UserStorage, key) {
      await storageReady;
      return getItem.call(this, key);
    });
    renderPage('alert', '/?view=list');

    act(() => locationService.push('/alerting/rules/recording?view=list'));
    await act(async () => releaseStorage());
    await ui.searchInput.find();

    expect(locationService.getLocation().pathname).toBe('/alerting/rules/recording');
    expect(searchParam()).toBeNull();
  });
});

describe('GMA rule list saved searches copied from the old rule list', () => {
  const LEGACY_SEARCHES: SavedSearch[] = [
    { id: 'old-cpu', name: 'Old CPUs', query: 'namespace:"Team Alerts" state:inactive cpu', isDefault: true },
    { id: 'old-ratios', name: 'Ratios', query: 'type:recording state:firing ratio', isDefault: false },
  ];

  it('copies each old search to its page in the new syntax, with its default', async () => {
    await saveCollection('legacy', LEGACY_SEARCHES);

    const { unmount } = renderPage('alert', '/?view=list');

    expect(await ui.searchInput.find()).toHaveValue('cpu folder:"Team Alerts" state:normal');
    expect(screen.getByText('Old CPUs (default)')).toBeInTheDocument();
    expect(await savedSearchNames()).toEqual(['Old CPUs']);
    unmount();

    renderPage('recording', '/?view=list');

    expect(await ui.searchInput.find()).toHaveValue('');
    expect(await savedSearchNames()).toEqual(['Ratios']);
  });

  it("leaves the old rule list's searches unchanged", async () => {
    await saveCollection('legacy', LEGACY_SEARCHES);

    renderPage('alert', '/?view=list');
    await ui.searchInput.find();

    expect(JSON.parse((await new UserStorage('alerting').getItem(STORAGE_KEYS.legacy)) ?? '')).toEqual(LEGACY_SEARCHES);
  });

  it('keeps the searches and default the user already has on the new page', async () => {
    await saveCollection('legacy', LEGACY_SEARCHES);
    await saveCollection('alert', [{ ...FULL_DISKS, isDefault: true }]);

    renderPage('alert', '/?view=list');

    expect(await ui.searchInput.find()).toHaveValue('disk');
    expect(screen.getByText('Full disks (default)')).toBeInTheDocument();
    expect(await savedSearchNames()).toEqual(['Full disks', 'Old CPUs']);
  });

  it('copies only once, so a deleted copy does not come back', async () => {
    await saveCollection('legacy', LEGACY_SEARCHES);
    const { unmount } = renderPage('alert', '/?view=list');
    await ui.searchInput.find();
    unmount();

    await saveCollection('alert', []);
    renderPage('alert', '/?view=list&search=');
    await userEvent.click(await ui.savedSearchesButton.find());

    expect(await screen.findByText(/no saved searches yet/i)).toBeInTheDocument();
  });

  it('finishes the copy when the old searches are not JSON, so it is not retried on every visit', async () => {
    await new UserStorage('alerting').setItem(STORAGE_KEYS.legacy, '{not json');

    renderPage('alert', '/?view=list');
    await ui.searchInput.find();

    await waitFor(async () =>
      expect(await new UserStorage('alerting').getItem('gmaRuleListSavedSearchesCopied')).toBe('true')
    );
  });

  it('retries a failed copy on the next visit without duplicating searches', async () => {
    await saveCollection('legacy', LEGACY_SEARCHES);
    const updateItem = UserStorage.prototype.updateItem;
    const failingWrite = jest.spyOn(UserStorage.prototype, 'updateItem').mockImplementation(function (
      this: UserStorage,
      key,
      update
    ) {
      return key === STORAGE_KEYS.recording
        ? Promise.reject(new Error('storage unavailable'))
        : updateItem.call(this, key, update);
    });
    const { unmount: leaveFirstVisit } = renderPage('alert', '/?view=list');
    // The failed copy still lets the page apply its default.
    expect(await ui.searchInput.find()).toHaveValue('cpu folder:"Team Alerts" state:normal');
    expect(await savedSearchNames()).toEqual(['Old CPUs']);
    leaveFirstVisit();
    failingWrite.mockRestore();

    const { unmount: leaveSecondVisit } = renderPage('recording', '/?view=list');
    expect(await savedSearchNames()).toEqual(['Ratios']);
    leaveSecondVisit();

    renderPage('alert', '/?view=list');
    expect(await savedSearchNames()).toEqual(['Old CPUs']);
  });
});
