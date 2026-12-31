import { fireEvent, render, screen } from '@testing-library/react';

import { type DataSourcePluginMeta, PluginType } from '@grafana/data';
import { locationService } from '@grafana/runtime';

import { DataSourceTypeCard } from './DataSourceTypeCard';

function createPlugin(overrides: Partial<DataSourcePluginMeta>): DataSourcePluginMeta {
  return {
    id: 'grafana-mongodb-datasource',
    name: 'MongoDB',
    type: PluginType.datasource,
    module: 'phantom',
    baseUrl: '',
    info: {
      author: { name: 'Grafana Labs' },
      description: 'MongoDB integration and data source',
      links: [{ url: '/plugins/grafana-mongodb-datasource', name: 'Learn more', target: '_self' }],
      logos: { small: '/img/plugins/mongodb.svg', large: '' },
      screenshots: [],
      updated: '',
      version: '',
    },
    ...overrides,
  };
}

describe('DataSourceTypeCard', () => {
  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('opens the plugin page when a phantom enterprise plugin is selected', () => {
    const onClick = jest.fn();
    const pushSpy = jest.spyOn(locationService, 'push').mockImplementation();

    render(<DataSourceTypeCard dataSourcePlugin={createPlugin({})} onClick={onClick} />);
    fireEvent.click(screen.getByText('MongoDB'));

    expect(pushSpy).toHaveBeenCalledWith('/plugins/grafana-mongodb-datasource');
    expect(onClick).not.toHaveBeenCalled();
  });

  it('opens the plugin page when an unlicensed plugin is selected', () => {
    const onClick = jest.fn();
    const pushSpy = jest.spyOn(locationService, 'push').mockImplementation();

    render(
      <DataSourceTypeCard
        dataSourcePlugin={createPlugin({ module: 'grafana-mongodb-datasource', unlicensed: true })}
        onClick={onClick}
      />
    );
    fireEvent.click(screen.getByText('MongoDB'));

    expect(pushSpy).toHaveBeenCalledWith('/plugins/grafana-mongodb-datasource');
    expect(onClick).not.toHaveBeenCalled();
  });

  it('creates the data source when a clickable plugin is selected', () => {
    const onClick = jest.fn();
    const pushSpy = jest.spyOn(locationService, 'push').mockImplementation();

    render(<DataSourceTypeCard dataSourcePlugin={createPlugin({ module: 'grafana-mongodb-datasource' })} onClick={onClick} />);
    fireEvent.click(screen.getByText('MongoDB'));

    expect(onClick).toHaveBeenCalledTimes(1);
    expect(pushSpy).not.toHaveBeenCalled();
  });
});
