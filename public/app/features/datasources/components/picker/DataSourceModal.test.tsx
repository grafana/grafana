import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { seedDataSources, watchDataSourceFallbacks } from 'test/helpers/seedDataSources';

import {
  type DataSourceInstanceSettings,
  type DataSourcePluginMeta,
  type GrafanaConfig,
  type PluginMetaInfo,
  PluginType,
  locationUtil,
} from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { type useDataSourceInstanceList } from '@grafana/runtime';
import { mockBoundingClientRect } from '@grafana/test-utils';

import { DataSourceModal, type DataSourceModalProps } from './DataSourceModal';

const pluginMetaInfo: PluginMetaInfo = {
  author: { name: '' },
  description: '',
  screenshots: [],
  version: '',
  updated: '',
  links: [],
  logos: { small: '', large: '' },
};

function createPluginMeta(name: string, builtIn: boolean): DataSourcePluginMeta {
  return {
    builtIn,
    name,
    id: name,
    type: PluginType.datasource,
    baseUrl: '',
    info: pluginMetaInfo,
    module: '',
    // The data source list only holds plugins with at least one capability
    metrics: true,
  };
}

function createDS(name: string, id: number, builtIn: boolean): DataSourceInstanceSettings {
  return {
    name: name,
    uid: name + 'uid',
    meta: createPluginMeta(name, builtIn),
    access: 'direct',
    jsonData: {},
    type: '',
    readOnly: true,
  };
}

const mockDS1 = createDS('mock.datasource.1', 1, false);
const mockDS2 = createDS('mock.datasource.2', 2, false);
const mockDSBuiltIn = createDS('mock.datasource.builtin', 3, true);

const mockDSList = [mockDS1, mockDS2, mockDSBuiltIn];

beforeAll(() => {
  mockBoundingClientRect();
});

const setup = (partialProps: Partial<DataSourceModalProps> = {}) => {
  window.HTMLElement.prototype.scrollIntoView = function () {};

  const props: DataSourceModalProps = {
    ...partialProps,
    onChange: partialProps.onChange || jest.fn(),
    onDismiss: partialProps.onDismiss || jest.fn(),
    current: partialProps.current || mockDS1,
  };

  return render(<DataSourceModal {...props} />);
};

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getTemplateSrv: () => {
    return {
      getVariables: () => [],
    };
  },
  // Lets a test make the data source list fail to load. The real hook still runs, to keep the hook order.
  useDataSourceInstanceList: (...args: Parameters<typeof useDataSourceInstanceList>) => {
    const result = jest.requireActual('@grafana/runtime').useDataSourceInstanceList(...args);
    return mockListError ? { isLoading: false, error: mockListError, items: [] } : result;
  },
}));

locationUtil.initialize({
  config: { appSubUrl: '/my-sub-path' } as GrafanaConfig,
  getTimeRangeForUrl: jest.fn(),
  getVariablesUrlParams: jest.fn(),
});

let mockListError: Error | undefined;
let fallbacks: ReturnType<typeof watchDataSourceFallbacks>;
beforeEach(() => {
  mockListError = undefined;
  seedDataSources(mockDSList, { legacySrv: 'none' });
  fallbacks = watchDataSourceFallbacks();
});

afterEach(() => {
  fallbacks.expectNoFallbacks(['list']);
});

function createMockDSList(count: number) {
  return Array.from({ length: count }, (_, i) => createDS(`datasource-${i}`, i, false));
}

describe('DataSourceDropdown', () => {
  it('should render', async () => {
    expect(() => setup()).not.toThrow();
    // Each DataSourceCard resolves its default-datasource status asynchronously; flush that before the test ends.
    await act(async () => {});
  });

  describe('configuration', () => {
    it('displays the configure new datasource when the list is empty', async () => {
      const user = userEvent.setup();
      setup();
      const searchBox = await screen.findByRole('searchbox');
      expect(searchBox).toBeInTheDocument();
      await user.click(searchBox!);
      await user.keyboard('foobarbaz'); //Search for a DS that should not exist

      expect(screen.queryAllByText('Configure a new data source')).toHaveLength(2);
      screen.queryAllByRole('link').forEach((link) => {
        // It should point to the new data source page including any sub url configured
        expect(link).toHaveAttribute('href', '/my-sub-path/connections/datasources/new');
      });
    });

    it('fetches the data sources that match the filter flags when no list is given', async () => {
      const logsDS = createDS('mock.logs', 4, false);
      logsDS.meta = { ...logsDS.meta, metrics: false, logs: true };
      seedDataSources([mockDS1, logsDS], { legacySrv: 'none' });

      render(<DataSourceModal onChange={() => {}} onDismiss={() => {}} current={logsDS.name} logs />);

      expect(await screen.findByText(logsDS.name, { selector: 'span' })).toBeInTheDocument();
      expect(screen.queryByText(mockDS1.name, { selector: 'span' })).not.toBeInTheDocument();
    });

    it('lists the given data sources instead of fetching them', async () => {
      render(
        <DataSourceModal
          onChange={() => {}}
          onDismiss={() => {}}
          current={mockDS1.name}
          metrics
          dataSources={[mockDS2]}
        />
      );
      await act(async () => {});

      expect(screen.getByText(mockDS2.name, { selector: 'span' })).toBeInTheDocument();
      expect(screen.queryByText(mockDS1.name, { selector: 'span' })).not.toBeInTheDocument();
    });

    it('shows an error instead of the empty state when the list fails to load', async () => {
      mockListError = new Error('boom');
      setup();

      const list = screen.getByTestId(selectors.components.DataSourcePicker.dataSourceList);
      expect(await within(list).findByRole('alert')).toHaveTextContent("Couldn't load data sources");
      expect(within(list).queryByText('Configure a new data source')).not.toBeInTheDocument();
    });

    it('shows a spinner instead of the empty state while it fetches the list', async () => {
      setup();

      const list = screen.getByTestId(selectors.components.DataSourcePicker.dataSourceList);
      expect(within(list).getByTestId('Spinner')).toBeInTheDocument();
      expect(within(list).queryByText('No data sources found')).not.toBeInTheDocument();

      expect(await screen.findByText(mockDS2.name, { selector: 'span' })).toBeInTheDocument();
      expect(within(list).queryByTestId('Spinner')).not.toBeInTheDocument();
    });
  });

  describe('interactions', () => {
    it('should be searchable', async () => {
      const user = userEvent.setup();
      setup();
      const searchBox = await screen.findByRole('searchbox');
      expect(searchBox).toBeInTheDocument();
      await user.click(searchBox!);

      await user.keyboard(mockDS2.name); //Search for xMockDS

      expect(screen.queryByText(mockDS1.name, { selector: 'span' })).toBeNull();
      expect(await screen.findByText(mockDS2.name, { selector: 'span' })).toBeInTheDocument();

      await user.keyboard('foobarbaz'); //Search for a DS that should not exist

      expect(await screen.findByText('No data sources found')).toBeInTheDocument();
    });

    it('should call the onChange handler with the correct datasource', async () => {
      const user = userEvent.setup();
      const onChange = jest.fn();
      setup({ onChange });
      await user.click(await screen.findByText(mockDS2.name, { selector: 'span' }));
      expect(onChange.mock.lastCall[0].name).toEqual(mockDS2.name);
    });
  });
});

describe('DataSourceDropdown with virtualized list', () => {
  const largeMockDSList = createMockDSList(100);

  beforeEach(() => {
    seedDataSources(largeMockDSList, { legacySrv: 'none' });
  });

  it('should render without errors', async () => {
    expect(() => setup({ current: largeMockDSList[0] })).not.toThrow();
    // Each DataSourceCard resolves its default-datasource status asynchronously; flush that before the test ends.
    await act(async () => {});
  });

  it('should render only a subset of items in the DOM', async () => {
    setup({ current: largeMockDSList[0] });
    const cards = await screen.findAllByTestId(/^data-testid data source card/);
    expect(cards.length).toBeGreaterThan(0);
    expect(cards.length).toBeLessThan(100);
  });

  it('should call onChange when a visible data source is clicked', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    setup({ onChange, current: largeMockDSList[0] });

    const cards = await screen.findAllByTestId(/^data-testid data source card/);
    const button = cards[1].querySelector('button')!;
    await user.click(button);
    expect(onChange).toHaveBeenCalledTimes(1);
  });

  it('should be searchable', async () => {
    const user = userEvent.setup();
    setup({ current: largeMockDSList[0] });
    const searchBox = await screen.findByRole('searchbox');
    await user.click(searchBox);

    await user.keyboard('datasource-50');

    expect(await screen.findByText('datasource-50', { selector: 'span' })).toBeInTheDocument();
    const cards = screen.getAllByTestId(/^data-testid data source card/);
    // Search should narrow the list significantly
    expect(cards.length).toBeLessThan(10);
  });

  it('should display empty state when search has no results', async () => {
    const user = userEvent.setup();
    setup({ current: largeMockDSList[0] });
    const searchBox = await screen.findByRole('searchbox');
    await user.click(searchBox);

    await user.keyboard('nonexistent-datasource-xyz');

    expect(await screen.findByText('No data sources found')).toBeInTheDocument();
  });
});
