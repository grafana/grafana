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

  it.each([
    ['phantom', {}],
    ['unlicensed', { module: 'grafana-mongodb-datasource', unlicensed: true }],
  ])('opens an external learn-more link externally when a %s plugin is selected', (_type, overrides) => {
    const onClick = jest.fn();
    const pushSpy = jest.spyOn(locationService, 'push').mockImplementation();
    const openSpy = jest.spyOn(window, 'open').mockImplementation(() => null);
    const plugin = createPlugin(overrides);

    render(
      <DataSourceTypeCard
        dataSourcePlugin={{
          ...plugin,
          info: {
            ...plugin.info,
            links: [{ url: 'https://grafana.com/products/cloud/', name: 'Learn more', target: '_blank' }],
          },
        }}
        onClick={onClick}
      />
    );
    fireEvent.click(screen.getByText('MongoDB'));

    expect(openSpy).toHaveBeenCalledWith('https://grafana.com/products/cloud/', '_blank', 'noopener,noreferrer');
    expect(pushSpy).not.toHaveBeenCalled();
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
