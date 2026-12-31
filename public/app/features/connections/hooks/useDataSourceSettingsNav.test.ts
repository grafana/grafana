import { getWrapper, renderHook } from 'test/test-utils';

import { getMockDataSource } from 'app/features/datasources/mocks/dataSourcesMocks';
import { initialDataSourceSettingsState, initialState } from 'app/features/datasources/state/reducers';
import { configureStore } from 'app/store/configureStore';
import { type StoreState } from 'app/types/store';

import { useDataSourceSettingsNav } from './useDataSourceSettingsNav';

jest.mock('react-router-dom-v5-compat', () => ({
  ...jest.requireActual('react-router-dom-v5-compat'),
  useParams: () => ({ uid: 'orphan' }),
}));

jest.mock('app/features/plugins/admin/state/hooks', () => ({
  ...jest.requireActual('app/features/plugins/admin/state/hooks'),
  useGetSingle: () => undefined,
}));

jest.mock('./useIsAlertingSupported', () => ({
  useIsAlertingSupported: () => ({ isSupported: false, isLoading: false }),
}));

const orphanedDataSource = { uid: 'orphan', name: 'Orphan test', pluginType: 'not-installed' };

function renderTitle(storeState: Partial<StoreState>) {
  const wrapper = getWrapper({ store: configureStore(storeState), renderWithRouter: true });
  return renderHook(() => useDataSourceSettingsNav(), { wrapper }).result.current.pageNav.text;
}

describe('useDataSourceSettingsNav', () => {
  it('titles the page with the loaded data source name', () => {
    const dataSource = getMockDataSource({ uid: 'orphan', name: 'Loaded' });

    const title = renderTitle({
      dataSources: { ...initialState, dataSource },
      dataSourceSettings: initialDataSourceSettingsState,
    });

    expect(title).toBe('Loaded');
  });

  // The data source of a plugin that is not installed never loads, so only the orphan state has its name.
  it('titles the page with the name of a data source whose plugin is not installed', () => {
    const title = renderTitle({
      dataSources: initialState,
      dataSourceSettings: { ...initialDataSourceSettingsState, loading: false, orphanedDataSource },
    });

    expect(title).toBe('Orphan test');
  });

  it('does not take the name of an orphan from another data source', () => {
    const title = renderTitle({
      dataSources: initialState,
      dataSourceSettings: {
        ...initialDataSourceSettingsState,
        loading: false,
        orphanedDataSource: { ...orphanedDataSource, uid: 'other' },
      },
    });

    expect(title).toBe('');
  });
});
