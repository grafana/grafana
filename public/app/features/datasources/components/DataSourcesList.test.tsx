import { renderHook, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { render } from 'test/test-utils';

import { selectors } from '@grafana/e2e-selectors';
import { getDatasourcePluginInstalledCheck } from '@grafana/runtime/internal';
import { mockBoundingClientRect } from '@grafana/test-utils';

import { getMockDataSource, getMockDataSources } from '../mocks/dataSourcesMocks';

import { DataSourcesListView, useIsPluginInstalled, type ViewProps } from './DataSourcesList';

// Mock the useFavoriteDatasources hook
const mockIsFavoriteDatasource = jest.fn();
const mockUseFavoriteDatasources = jest.fn(() => ({
  enabled: true,
  isLoading: false,
  isFavoriteDatasource: mockIsFavoriteDatasource,
  favoriteDatasources: [],
  initialFavoriteDataSources: [],
  addFavoriteDatasource: jest.fn(),
  removeFavoriteDatasource: jest.fn(),
  toggleFavoriteDatasource: jest.fn(),
}));

jest.mock('@grafana/runtime', () => {
  const runtime = jest.requireActual('@grafana/runtime');
  return {
    ...runtime,
    useFavoriteDatasources: () => mockUseFavoriteDatasources(),
  };
});

jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  getDatasourcePluginInstalledCheck: jest.fn(),
}));

// Mock the useQueryParams hook
const mockUpdateQueryParams = jest.fn();
const mockUseQueryParams = jest.fn(() => [{ starred: undefined }, mockUpdateQueryParams]);

jest.mock('app/core/hooks/useQueryParams', () => ({
  useQueryParams: () => mockUseQueryParams(),
}));

const setup = (overrides: Partial<ViewProps> = {}) => {
  const defaultProps = {
    dataSources: getMockDataSources(3),
    dataSourcesCount: 3,
    isLoading: false,
    hasCreateRights: true,
    hasWriteRights: true,
    hasExploreRights: true,
    showFavoritesOnly: false,
    handleFavoritesCheckboxChange: jest.fn(),
    ...overrides,
  };

  return render(<DataSourcesListView {...defaultProps} />);
};

describe('<DataSourcesList>', () => {
  beforeAll(() => {
    mockBoundingClientRect({ height: 500, width: 800 });
  });

  beforeEach(() => {
    jest.clearAllMocks();
    mockUseQueryParams.mockReturnValue([{ starred: undefined }, mockUpdateQueryParams]);
  });

  it('should render action bar', async () => {
    setup();

    expect(await screen.findByPlaceholderText('Search by name or type')).toBeInTheDocument();
    expect(await screen.findByRole('combobox', { name: 'Sort' })).toBeInTheDocument();
  });

  it('should render list of datasources', async () => {
    setup();

    expect(await screen.findAllByRole('listitem')).toHaveLength(3);
    expect(await screen.findAllByRole('link', { name: /dataSource-/i })).toHaveLength(3);
    expect(await screen.findAllByRole('link', { name: /Build a dashboard/i })).toHaveLength(3);
    expect(await screen.findAllByRole('link', { name: 'Explore' })).toHaveLength(3);
  });

  it('should mark the data sources whose plugin is not installed', async () => {
    setup({
      dataSources: [
        ...getMockDataSources(1, { type: 'installed' }),
        getMockDataSource({ uid: 'orphan', name: 'Orphan', type: 'not-installed' }),
      ],
      dataSourcesCount: 2,
      isPluginInstalled: (type) => type === 'installed',
    });

    const orphanCard = await screen.findByTestId(selectors.pages.DataSources.dataSources('Orphan'));
    expect(within(orphanCard).getByText('Plugin not installed')).toBeVisible();
    expect(screen.getAllByText('Plugin not installed')).toHaveLength(1);
  });

  // Neither works without the plugin.
  it('should not offer to build a dashboard or explore with a data source whose plugin is not installed', async () => {
    setup({
      dataSources: [
        ...getMockDataSources(1, { type: 'installed' }),
        getMockDataSource({ uid: 'orphan', name: 'Orphan', type: 'not-installed' }),
      ],
      dataSourcesCount: 2,
      isPluginInstalled: (type) => type === 'installed',
    });

    const orphanCard = await screen.findByTestId(selectors.pages.DataSources.dataSources('Orphan'));
    expect(within(orphanCard).queryByRole('link', { name: /Build a dashboard/i })).not.toBeInTheDocument();
    expect(within(orphanCard).queryByRole('link', { name: 'Explore' })).not.toBeInTheDocument();
    expect(screen.getAllByRole('link', { name: /Build a dashboard/i })).toHaveLength(1);
    expect(screen.getAllByRole('link', { name: 'Explore' })).toHaveLength(1);
  });

  it('should not mark any data source while the installed plugins are unknown', async () => {
    setup();

    expect(await screen.findAllByRole('listitem')).toHaveLength(3);
    expect(screen.queryByText('Plugin not installed')).not.toBeInTheDocument();
  });

  it('should virtualize long datasource lists', async () => {
    setup({
      dataSources: getMockDataSources(200),
      dataSourcesCount: 200,
    });

    const listItems = await screen.findAllByRole('listitem');
    expect(listItems.length).toBeGreaterThan(0);
    expect(listItems.length).toBeLessThan(200);
    expect(screen.queryByRole('link', { name: 'dataSource-199' })).not.toBeInTheDocument();
  });

  it('should increase overscan during keyboard navigation', async () => {
    setup({
      dataSources: getMockDataSources(200),
      dataSourcesCount: 200,
    });

    const initialItems = await screen.findAllByRole('listitem');
    expect(initialItems.length).toBeLessThan(200);

    const user = userEvent.setup();
    await user.tab();

    // After Tab, more items should be rendered due to increased overscan,
    // but not necessarily all of them (overscan is capped)
    await waitFor(() => expect(screen.getAllByRole('listitem').length).toBeGreaterThan(initialItems.length));
    const itemsAfterTab = screen.getAllByRole('listitem');
    expect(itemsAfterTab.length).toBeGreaterThan(initialItems.length);
  });

  it('should render loading skeletons when loading', async () => {
    setup({ isLoading: true, dataSourcesCount: 10 });

    const list = await screen.findByRole('list');
    expect(list).toBeInTheDocument();
    // LOADING_SKELETON_COUNT = 20
    await waitFor(() => expect(list.children).toHaveLength(20));
  });

  it('should show the load error instead of the empty state', async () => {
    setup({ dataSources: [], dataSourcesCount: 0, loadError: 'Network error' });

    expect(await screen.findByText("Couldn't load the data sources")).toBeInTheDocument();
    expect(screen.getByText('Network error')).toBeInTheDocument();
    expect(screen.queryByText('No data sources defined')).not.toBeInTheDocument();
  });

  it('should have aria-label on list elements', async () => {
    setup();

    const list = await screen.findByRole('list');
    expect(list).toHaveAttribute('aria-label', 'Data sources');
  });

  describe('Favorites functionality', () => {
    it('should render favorites checkbox when feature toggle is enabled', async () => {
      setup({ favoriteDataSources: mockUseFavoriteDatasources() });

      const checkbox = await screen.findByRole('checkbox', { name: 'Starred' });
      expect(checkbox).toBeInTheDocument();
      expect(checkbox).not.toBeChecked();
    });

    it('should not render favorites checkbox when favorite data sources are not enabled', async () => {
      setup();

      expect(await screen.findByPlaceholderText('Search by name or type')).toBeInTheDocument();
      expect(screen.queryByRole('checkbox', { name: 'Starred' })).not.toBeInTheDocument();
    });

    it('should render favorites checkbox as checked when value is true', async () => {
      setup({ showFavoritesOnly: true, favoriteDataSources: mockUseFavoriteDatasources() });

      const checkbox = await screen.findByRole('checkbox', { name: 'Starred' });
      expect(checkbox).toBeChecked();
    });

    it('should filter datasources to show only favorites when showFavoritesOnly is true', async () => {
      // Mock the isFavoriteDatasource function to return true for specific datasources
      const mockIsFavoriteDatasource = jest.fn((uid: string) => uid === 'uid-0' || uid === 'uid-2');

      setup({
        showFavoritesOnly: true,
        favoriteDataSources: {
          ...mockUseFavoriteDatasources(),
          isFavoriteDatasource: mockIsFavoriteDatasource,
        },
      });

      // Should only show 2 datasources (uid-0 and uid-2) instead of all 3
      const listItems = await screen.findAllByRole('listitem');
      expect(listItems).toHaveLength(2);

      // Verify the correct datasources are shown
      expect(screen.getByRole('link', { name: 'dataSource-0' })).toBeInTheDocument();
      expect(screen.getByRole('link', { name: 'dataSource-2' })).toBeInTheDocument();
      expect(screen.queryByRole('link', { name: 'dataSource-1' })).not.toBeInTheDocument();
    });
  });
});

describe('useIsPluginInstalled', () => {
  it('should answer with the check of the installed plugins', async () => {
    const isInstalled = (type: string) => (type === 'unresolved' ? undefined : type === 'postgres');
    jest.mocked(getDatasourcePluginInstalledCheck).mockResolvedValue(isInstalled);

    const { result } = renderHook(() => useIsPluginInstalled());

    await waitFor(() => expect(result.current).toBeDefined());
    expect(result.current?.('postgres')).toBe(true);
    expect(result.current?.('not-installed')).toBe(false);
    expect(result.current?.('unresolved')).toBeUndefined();
  });

  it('should stay unknown when the installed plugins cannot be loaded', async () => {
    jest.mocked(getDatasourcePluginInstalledCheck).mockRejectedValue(new Error('Plugin metas failed to load'));

    const { result } = renderHook(() => useIsPluginInstalled());

    await waitFor(() => expect(getDatasourcePluginInstalledCheck).toHaveBeenCalled());
    expect(result.current).toBeUndefined();
  });
});
