import { screen } from '@testing-library/react';
import { render } from 'test/test-utils';

import { type DataSourceSettings } from '@grafana/data';
import { config } from '@grafana/runtime';
import { ContextSrv, setContextSrv } from 'app/core/services/context_srv';
import { getMockDataSources } from 'app/features/datasources/mocks/dataSourcesMocks';
import { useLoadDataSources } from 'app/features/datasources/state/hooks';
import { AccessControlAction } from 'app/types/accessControl';

import { datasourcePlugin } from '../mocks/catalogPlugin.mock';

import ConnectionsTab, { ConnectionsList } from './ConnectionsTab';

const actualHooks = jest.requireActual('app/features/datasources/state/hooks.ts');

jest.mock('app/features/datasources/state/hooks.ts', () => ({
  ...jest.requireActual('app/features/datasources/state/hooks.ts'),
  useLoadDataSource: jest.fn().mockReturnValue({ isLoading: false }),
  useLoadDataSources: jest.fn(),
}));

jest.mock('app/features/datasources/state/selectors.ts', () => ({
  ...jest.requireActual('app/features/datasources/state/selectors.ts'),
  getDataSources: jest.fn(() => 'getDataSources mock implementation'),
}));

const setupContextSrv = () => {
  const testContextSrv = new ContextSrv();
  testContextSrv.user.permissions = {
    [AccessControlAction.DataSourcesCreate]: true,
    [AccessControlAction.DataSourcesWrite]: true,
    [AccessControlAction.DataSourcesExplore]: true,
  };

  setContextSrv(testContextSrv);
};

describe('<ConnectionsTab>', () => {
  const oldExporeEnabled = config.exploreEnabled;
  config.exploreEnabled = true;
  beforeEach(() => {
    jest.mocked(useLoadDataSources).mockImplementation(actualHooks.useLoadDataSources);
  });

  afterEach(() => {
    jest.clearAllMocks();
  });

  afterAll(() => {
    config.exploreEnabled = oldExporeEnabled;
  });

  it('should only render list of datasources with type=plugin.id', async () => {
    setupContextSrv();
    const mockedConnections = getMockDataSources(3, { type: datasourcePlugin.id });
    mockedConnections[2].type = 'other-plugin-id';
    jest.requireMock('app/features/datasources/state/selectors.ts').getDataSources.mockReturnValue(mockedConnections);

    render(<ConnectionsTab plugin={datasourcePlugin} />);

    expect(await screen.findAllByRole('listitem')).toHaveLength(2);
    expect(await screen.findByRole('link', { name: /Connections - Data sources/i })).toBeVisible();
    expect(await screen.findAllByRole('link', { name: /Build a dashboard/i })).toHaveLength(2);
    expect(await screen.findAllByRole('link', { name: 'Explore' })).toHaveLength(2);
  });

  it('should render add new datasource button when no datasources are defined', async () => {
    setupContextSrv();
    jest
      .requireMock('app/features/datasources/state/selectors.ts')
      .getDataSources.mockReturnValue(getMockDataSources(1));
    render(<ConnectionsTab plugin={datasourcePlugin} />);

    expect(screen.getByText('Add new data source')).toBeVisible();
    expect(screen.getByText(`No data sources defined`)).toBeVisible();
  });

  it('should show the load error when the data sources fail to load', async () => {
    setupContextSrv();
    jest.mocked(useLoadDataSources).mockReturnValue({ isLoading: false, dataSources: [], loadError: 'Network error' });
    jest.requireMock('app/features/datasources/state/selectors.ts').getDataSources.mockReturnValue([]);

    render(<ConnectionsTab plugin={datasourcePlugin} />);

    expect(screen.getByText("Couldn't load the data sources")).toBeVisible();
    expect(screen.getByText('Network error')).toBeVisible();
    expect(screen.queryByText('No data sources defined')).not.toBeInTheDocument();
  });

  describe('<ConnectionsList>', () => {
    it('should render list of datasources', async () => {
      const dss = getMockDataSources(2, { type: datasourcePlugin.id });
      render(
        <ConnectionsList
          plugin={datasourcePlugin}
          hasExploreRights={true}
          isLoading={false}
          hasWriteRights={true}
          dataSources={dss}
          dataSourcesCount={dss.length}
        />
      );

      expect(await screen.findAllByRole('listitem')).toHaveLength(2);
      expect(await screen.findByRole('link', { name: /Connections - Data sources/i })).toBeVisible();
      expect(await screen.findAllByRole('link', { name: /Build a dashboard/i })).toHaveLength(2);
      expect(await screen.findAllByRole('link', { name: 'Explore' })).toHaveLength(2);
    });

    it('should not render Explore button when user has no access', async () => {
      const dss = getMockDataSources(2, { type: datasourcePlugin.id });
      render(
        <ConnectionsList
          plugin={datasourcePlugin}
          hasExploreRights={false}
          isLoading={false}
          hasWriteRights={true}
          dataSources={dss}
          dataSourcesCount={dss.length}
        />
      );

      expect(await screen.findAllByRole('listitem')).toHaveLength(2);
      expect(await screen.findByRole('link', { name: /Connections - Data sources/i })).toBeVisible();
      expect(await screen.findAllByRole('link', { name: /Build a dashboard/i })).toHaveLength(2);
      expect(screen.queryAllByRole('link', { name: 'Explore' })).toHaveLength(0);
    });

    it('should render add new datasource button when no datasources are defined', async () => {
      const dss = [] as DataSourceSettings[];
      render(
        <ConnectionsList
          plugin={datasourcePlugin}
          hasExploreRights={true}
          isLoading={false}
          hasWriteRights={true}
          dataSources={dss}
          dataSourcesCount={dss.length}
        />
      );

      expect(screen.getByText('Add new data source')).toBeVisible();
      expect(screen.getByText(`No data sources defined`)).toBeVisible();
    });

    it('should render the load error instead of the empty state', async () => {
      render(
        <ConnectionsList
          plugin={datasourcePlugin}
          hasExploreRights={true}
          isLoading={false}
          loadError="Network error"
          hasWriteRights={true}
          dataSources={[]}
          dataSourcesCount={0}
        />
      );

      expect(screen.getByText("Couldn't load the data sources")).toBeVisible();
      expect(screen.getByText('Network error')).toBeVisible();
      expect(screen.queryByText('No data sources defined')).not.toBeInTheDocument();
    });
  });
});
