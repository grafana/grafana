import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { getDataSourceInstanceList, getDefaultDataSourceInstanceListItem } from '@grafana/runtime';
import { contextSrv } from 'app/core/services/context_srv';
import { type PluginDashboard } from 'app/types/plugins';

import DashboardsTable, { type Props } from './DashboardsTable';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstanceList: jest.fn(),
  getDefaultDataSourceInstanceListItem: jest.fn(),
}));

const props: Props = {
  dashboards: [],
  onImport: jest.fn(),
  onRemove: jest.fn(),
};

const setup = (propOverrides?: object) => {
  Object.assign(props, propOverrides);

  render(<DashboardsTable {...props} />);
};

describe('DashboardsTable', () => {
  let mockDashboard: PluginDashboard;

  beforeEach(() => {
    mockDashboard = {
      dashboardId: 0,
      description: '',
      imported: false,
      importedRevision: 0,
      importedUri: '',
      importedUrl: '',
      path: 'dashboards/carbon_metrics.json',
      pluginId: 'graphite',
      removed: false,
      revision: 0,
      slug: '',
      title: 'Graphite Carbon Metrics',
      uid: '',
    };
  });

  it('should render with no dashboards provided', () => {
    expect(() => setup()).not.toThrow();
    expect(screen.queryAllByRole('row').length).toEqual(0);
  });

  it('should render a row for each dashboard provided', () => {
    const mockDashboards = [mockDashboard, { ...mockDashboard, title: 'Graphite Carbon Metrics 2' }];
    setup({
      dashboards: mockDashboards,
    });

    expect(screen.getAllByRole('row').length).toEqual(2);
    mockDashboards.forEach((dashboard) => {
      expect(screen.getByRole('cell', { name: dashboard.title })).toBeInTheDocument();
    });
  });

  it('shows an import button if the dashboard has not been imported yet', async () => {
    const mockDashboards = [mockDashboard];
    setup({
      dashboards: mockDashboards,
    });

    const importButton = screen.getByRole('button', { name: 'Import' });
    expect(importButton).toBeInTheDocument();
    await userEvent.click(importButton);
    expect(props.onImport).toHaveBeenCalledWith(mockDashboards[0], false);
  });

  it('shows a re-import button if the dashboard has been imported and the revision id has not changed', async () => {
    const mockDashboards = [{ ...mockDashboard, imported: true }];
    setup({
      dashboards: mockDashboards,
    });

    const reimportButton = screen.getByRole('button', { name: 'Re-import' });
    expect(reimportButton).toBeInTheDocument();
    await userEvent.click(reimportButton);
    expect(props.onImport).toHaveBeenCalledWith(mockDashboards[0], true);
  });

  it('shows an update button if the dashboard has been imported and the revision id has changed', async () => {
    const mockDashboards = [{ ...mockDashboard, imported: true, revision: 1 }];
    setup({
      dashboards: mockDashboards,
    });

    const updateButton = screen.getByRole('button', { name: 'Update' });
    expect(updateButton).toBeInTheDocument();
    await userEvent.click(updateButton);
    expect(props.onImport).toHaveBeenCalledWith(mockDashboards[0], true);
  });

  it('shows a delete button if the dashboard has been imported', async () => {
    const mockDashboards = [{ ...mockDashboard, imported: true }];
    setup({
      dashboards: mockDashboards,
    });

    const deleteButton = screen.getByRole('button', { name: 'Delete dashboard' });
    expect(deleteButton).toBeInTheDocument();
    await userEvent.click(deleteButton);
    expect(props.onRemove).toHaveBeenCalledWith(mockDashboards[0]);
  });
});

describe('DashboardsTable with dashboards that use other data sources', () => {
  const cloudwatchInput = { name: 'DS_CW', label: 'CloudWatch', pluginId: 'cloudwatch', pluginName: 'CloudWatch' };
  const base: PluginDashboard = {
    dashboardId: 0,
    description: '',
    imported: false,
    importedRevision: 0,
    importedUri: '',
    importedUrl: '',
    path: 'dashboards/native.json',
    pluginId: 'grafana-amazonprometheus-datasource',
    removed: false,
    revision: 0,
    slug: '',
    title: 'Prometheus Stats',
    uid: '',
  };
  const crossSource: PluginDashboard = {
    ...base,
    path: 'dashboards/usage.json',
    title: 'AMP Usage',
    dataSources: [cloudwatchInput],
  };

  const setupCrossSource = (cloudwatchSources: Array<{ name: string; isDefault?: boolean }>, canCreate = true) => {
    const items = cloudwatchSources.map((ds) => ({ uid: ds.name, type: 'cloudwatch', name: ds.name, meta: {} }));
    jest.mocked(getDataSourceInstanceList).mockResolvedValue(items as never);
    jest
      .mocked(getDefaultDataSourceInstanceListItem)
      .mockResolvedValue(items.find((item, i) => cloudwatchSources[i].isDefault) as never);
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(canCreate);
    const onImport = jest.fn();
    render(<DashboardsTable dashboards={[base, crossSource]} onImport={onImport} onRemove={jest.fn()} />);
    return onImport;
  };

  afterEach(() => jest.restoreAllMocks());

  it('groups dashboards that need other data sources in their own section', async () => {
    setupCrossSource([{ name: 'cw-a' }]);

    expect(await screen.findByRole('heading', { name: 'Built for this data source' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'For this data source, using other data sources' })).toBeInTheDocument();
  });

  it('imports with the only compatible data source, without a dropdown', async () => {
    const onImport = setupCrossSource([{ name: 'cw-a' }]);

    expect(await screen.findByText('cw-a')).toBeInTheDocument();
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
    await userEvent.click(screen.getAllByRole('button', { name: 'Import' })[1]);

    expect(onImport).toHaveBeenCalledWith(crossSource, false, { DS_CW: 'cw-a' });
  });

  it('preselects the default data source and imports with the one the user picks', async () => {
    const onImport = setupCrossSource([{ name: 'cw-a' }, { name: 'cw-b', isDefault: true }]);

    expect(await screen.findByText('cw-b (default)')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('combobox', { name: 'CloudWatch data source' }));
    await userEvent.click(await screen.findByText('cw-a'));
    await userEvent.click(screen.getAllByRole('button', { name: 'Import' })[1]);

    expect(onImport).toHaveBeenCalledWith(crossSource, false, { DS_CW: 'cw-a' });
  });

  it('ignores built-in data sources', async () => {
    const items = [
      { uid: 'cw-a', type: 'cloudwatch', name: 'cw-a', meta: {} },
      { uid: 'grafana', type: 'datasource', name: '-- Grafana --', meta: { builtIn: true } },
    ];
    jest.mocked(getDataSourceInstanceList).mockResolvedValue(items as never);
    jest.mocked(getDefaultDataSourceInstanceListItem).mockResolvedValue(items[0] as never);
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    const onImport = jest.fn();
    render(<DashboardsTable dashboards={[base, crossSource]} onImport={onImport} onRemove={jest.fn()} />);

    expect(await screen.findByText('cw-a')).toBeInTheDocument();
    expect(screen.queryByText('-- Grafana --')).not.toBeInTheDocument();
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
    await userEvent.click(screen.getAllByRole('button', { name: 'Import' })[1]);

    expect(onImport).toHaveBeenCalledWith(crossSource, false, { DS_CW: 'cw-a' });
  });

  it('keeps data sources that match the required type through an alias', async () => {
    const items = [
      { uid: 'cw-a', type: 'grafana-cloudwatch-datasource', name: 'cw-a', meta: { aliasIDs: ['cloudwatch'] } },
    ];
    jest.mocked(getDataSourceInstanceList).mockResolvedValue(items as never);
    jest.mocked(getDefaultDataSourceInstanceListItem).mockResolvedValue(items[0] as never);
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    const onImport = jest.fn();
    render(<DashboardsTable dashboards={[base, crossSource]} onImport={onImport} onRemove={jest.fn()} />);

    expect(await screen.findByText('cw-a')).toBeInTheDocument();
    await userEvent.click(screen.getAllByRole('button', { name: 'Import' })[1]);

    expect(onImport).toHaveBeenCalledWith(crossSource, false, { DS_CW: 'cw-a' });
  });

  it('keeps import disabled until the data sources have loaded', async () => {
    let resolveList: (items: never) => void = () => {};
    jest.mocked(getDataSourceInstanceList).mockReturnValue(new Promise((resolve) => (resolveList = resolve)));
    jest.mocked(getDefaultDataSourceInstanceListItem).mockResolvedValue(undefined as never);
    jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
    render(<DashboardsTable dashboards={[base, crossSource]} onImport={jest.fn()} onRemove={jest.fn()} />);

    const importButtons = screen.getAllByRole('button', { name: 'Import' });
    expect(importButtons[0]).toBeEnabled();
    expect(importButtons[1]).toBeDisabled();
    expect(screen.queryByText('Requires CloudWatch')).not.toBeInTheDocument();

    resolveList([{ uid: 'cw-a', type: 'cloudwatch', name: 'cw-a', meta: {} }] as never);
    expect(await screen.findByText('cw-a')).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: 'Import' })[1]).toBeEnabled();
  });

  it('disables import and explains why when no compatible data source exists', async () => {
    const onImport = setupCrossSource([]);

    expect(await screen.findByText('Requires CloudWatch')).toBeInTheDocument();
    const importButtons = screen.getAllByRole('button', { name: 'Import' });
    expect(importButtons[0]).toBeEnabled(); // native dashboard is unaffected
    expect(importButtons[1]).toBeDisabled();
    await userEvent.click(importButtons[1]);
    expect(onImport).not.toHaveBeenCalled();
  });

  it('keeps the flat list when no dashboard needs another data source', () => {
    render(<DashboardsTable dashboards={[base]} onImport={jest.fn()} onRemove={jest.fn()} />);

    expect(screen.queryByRole('heading')).not.toBeInTheDocument();
  });
});
