import { act, render, screen, waitFor, within } from 'test/test-utils';

import { applyFieldOverrides, arrayToDataFrame, createTheme, DataFrameView } from '@grafana/data';
import { ManagerKind } from 'app/features/apiserver/types';
import { type DashboardQueryResult, type QueryResponse } from 'app/features/search/service/types';
import { appendFrame } from 'app/features/search/service/utils';
import { initialState, SearchStateManager } from 'app/features/search/state/SearchStateManager';
import { configureStore } from 'app/store/configureStore';

import { type BrowseDashboardsPermissions } from '../types';

import { SearchView } from './SearchView';

type Hit = Pick<DashboardQueryResult, 'kind' | 'uid' | 'managedBy'>;

const pluginDashboard: Hit = { kind: 'dashboard', uid: 'plugin-dashboard', managedBy: ManagerKind.Plugin };
const pluginFolder: Hit = {
  kind: 'folder',
  uid: 'plugin-folder',
  managedBy: { kind: 'plugin', id: 'my-app', allowEdits: false },
};
const repoFolder: Hit = { kind: 'folder', uid: 'repo-folder', managedBy: ManagerKind.Repo };
// The root folder of a folder repository shares the repository's name
const repoRootFolder: Hit = { kind: 'folder', uid: 'repo-a', managedBy: { kind: ManagerKind.Repo, id: 'repo-a' } };
const repoNestedFolder: Hit = {
  kind: 'folder',
  uid: 'nested-folder',
  managedBy: { kind: ManagerKind.Repo, id: 'repo-a' },
};

function resultsFrame(hits: Hit[]) {
  const data = arrayToDataFrame(hits.map((hit) => ({ ...hit, name: hit.uid, tags: [] })));
  return applyFieldOverrides({
    data: [data],
    fieldConfig: { defaults: {}, overrides: [] },
    replaceVariables: (value) => value,
    theme: createTheme(),
  })[0];
}

function getSelectAll() {
  return within(screen.getByRole('columnheader', { name: '' })).getByRole('checkbox');
}

async function setup(
  firstPage: Hit[],
  nextPage: Hit[] = [],
  store = configureStore(),
  permissions: BrowseDashboardsPermissions = { canEditFolders: true, canEditDashboards: true }
) {
  const frame = resultsFrame(firstPage);
  const totalRows = firstPage.length + nextPage.length;
  let finishLoading!: () => void;
  const loading = new Promise<void>((resolve) => {
    finishLoading = resolve;
  });
  const result: QueryResponse = {
    view: new DataFrameView(frame),
    totalRows,
    isItemLoaded: (index) => index < frame.length,
    loadMoreItems: () => loading,
  };
  const searchState = { ...initialState, query: 'folder', result };
  const searchStateManager = new SearchStateManager(searchState);
  const view = (height: number) => (
    <SearchView
      width={800}
      height={height}
      permissions={permissions}
      searchState={searchState}
      searchStateManager={searchStateManager}
    />
  );
  const { user, rerender } = await act(async () => render(view(500), { store }));
  return {
    user,
    store,
    appendNextPage: () => appendFrame(frame, resultsFrame(nextPage)),
    finishLoading,
    resize: (height: number) => rerender(view(height)),
  };
}

describe('filtered dashboard selection', () => {
  it('disables the plugin folder row and selects only editable results with the header', async () => {
    const { user, store } = await setup([pluginFolder, repoFolder, pluginDashboard]);
    const row = await screen.findByRole('row', { name: /plugin-folder/ });
    const checkbox = within(row).getByRole('checkbox');
    expect(checkbox).toBeDisabled();

    const header = getSelectAll();
    await user.click(header);

    expect(store.getState().browseDashboards.selectedItems.folder).toEqual({ 'repo-folder': true });
    expect(store.getState().browseDashboards.selectedItems.dashboard).toEqual({ 'plugin-dashboard': true });
    expect(getSelectAll()).toBeChecked();
    await user.hover(screen.getByRole('checkbox', { name: 'Select' }));
    expect(await screen.findByText('This resource is managed externally and is read-only')).toBeVisible();
  });

  it("disables the row of a folder repository's root folder and leaves it out of the header selection", async () => {
    const { user, store } = await setup([repoRootFolder, repoNestedFolder]);
    const rootFolderCheckbox = async () =>
      within(await screen.findByRole('row', { name: /repo-a/ })).getByRole('checkbox');
    expect(await rootFolderCheckbox()).toBeDisabled();

    await user.click(getSelectAll());

    expect(store.getState().browseDashboards.selectedItems.folder).toEqual({ 'nested-folder': true });
    // The header click re-renders the rows, so the checkbox is read again
    await user.hover(await rootFolderCheckbox());
    expect(
      await screen.findByText("This folder is the root of a repository and can't be moved or deleted")
    ).toBeVisible();
  });

  it('keeps select-all enabled but selects nothing when every search result is a locked folder', async () => {
    const { user, store } = await setup([pluginFolder]);

    await user.click(getSelectAll());

    expect(store.getState().browseDashboards.selectedItems.folder).toEqual({});
    expect(getSelectAll()).not.toBeChecked();
  });

  it('shows a locked folder row like other folder rows to a user who can only edit dashboards', async () => {
    await setup([pluginFolder, repoFolder], [], configureStore(), { canEditFolders: false, canEditDashboards: true });

    const lockedCheckbox = within(await screen.findByRole('row', { name: /plugin-folder/ })).getByRole('checkbox');
    const otherCheckbox = within(screen.getByRole('row', { name: /repo-folder/ })).getByRole('checkbox');
    expect(lockedCheckbox).toBeEnabled();
    expect(otherCheckbox).toBeEnabled();
  });

  it('selects editable results appended since the header rendered', async () => {
    const { user, store, appendNextPage, finishLoading } = await setup([pluginFolder, pluginDashboard], [repoFolder]);

    appendNextPage();
    await user.click(getSelectAll());

    expect(store.getState().browseDashboards.selectedItems.folder).toEqual({ 'repo-folder': true });
    expect(store.getState().browseDashboards.selectedItems.dashboard).toEqual({ 'plugin-dashboard': true });
    await act(async () => finishLoading());
  });

  it('shows a covered read-only plugin folder as checked in filtered results', async () => {
    const store = configureStore({
      browseDashboards: {
        rootItems: undefined,
        childrenByParentUID: {},
        openFolders: {},
        selectedItems: { folder: { parent: true, [pluginFolder.uid]: true }, dashboard: {}, panel: {}, $all: false },
      },
    });
    await setup([pluginFolder], [], store);

    const row = screen.getByRole('row', { name: /plugin-folder/ });
    const checkbox = within(row).getByRole('checkbox');
    expect(checkbox).toBeDisabled();
    expect(checkbox).toBeChecked();
  });

  it('keeps a plugin folder selectable unless its plugin is known not to allow edits', async () => {
    const editable: Hit = {
      kind: 'folder',
      uid: 'editable-plugin-folder',
      managedBy: { kind: 'plugin', id: 'my-app', allowEdits: true },
    };
    const unknown: Hit = { kind: 'folder', uid: 'unknown-plugin-folder', managedBy: { kind: 'plugin', id: 'my-app' } };
    const { user, store } = await setup([editable, unknown, pluginFolder]);

    expect(
      within(await screen.findByRole('row', { name: /editable-plugin-folder/ })).getByRole('checkbox')
    ).toBeEnabled();
    expect(within(screen.getByRole('row', { name: /unknown-plugin-folder/ })).getByRole('checkbox')).toBeEnabled();
    expect(within(screen.getByRole('row', { name: /(^|\s)plugin-folder/ })).getByRole('checkbox')).toBeDisabled();
    await user.click(getSelectAll());

    expect(store.getState().browseDashboards.selectedItems.folder).toEqual({
      'editable-plugin-folder': true,
      'unknown-plugin-folder': true,
    });
  });

  it('skips locked folders when extending selection to a newly loaded page', async () => {
    const firstPage = Array.from({ length: 40 }, (_, i) => ({ ...pluginDashboard, uid: `dashboard-${i}` }));
    const { user, store, resize, appendNextPage, finishLoading } = await setup(firstPage, [pluginFolder, repoFolder]);
    await user.click(getSelectAll());
    expect(getSelectAll()).toBeChecked();

    // Reveal the next page after selecting the first one.
    resize(2000);
    await act(async () => {
      appendNextPage();
      finishLoading();
    });

    await waitFor(() =>
      expect(store.getState().browseDashboards.selectedItems.folder).toEqual({ 'repo-folder': true })
    );
  });
});
