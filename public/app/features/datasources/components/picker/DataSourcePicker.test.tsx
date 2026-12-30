import { act, findByText, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { seedDataSources, watchDataSourceFallbacks } from 'test/helpers/seedDataSources';

import {
  type DataSourceInstanceSettings,
  type DataSourcePluginMeta,
  type GrafanaConfig,
  type PluginMetaInfo,
  PluginType,
  type ScopedVars,
  locationUtil,
} from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { type useDataSourceInstanceList, type useDataSourceInstanceListItem } from '@grafana/runtime';
import { mockBoundingClientRect } from '@grafana/test-utils';
import { ModalRoot, ModalsProvider } from '@grafana/ui';

import { DataSourcePicker, type DataSourcePickerProps } from './DataSourcePicker';
import { INTERACTION_ITEM } from './interaction';
import * as utils from './utils';

jest.mock('./utils', () => makeSpyable('./utils'));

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
const MockDSBuiltIn = createDS('mock.datasource.builtin', 3, true);

const mockDSList = [mockDS1, mockDS2, MockDSBuiltIn];

async function setupOpenDropdown(user: UserEvent, props: DataSourcePickerProps) {
  const dropdown = render(<DataSourcePicker {...props}></DataSourcePicker>);
  const searchBox = dropdown.container.querySelector('input');
  expect(searchBox).toBeInTheDocument();
  await user.click(searchBox!);
}

locationUtil.initialize({
  config: { appSubUrl: '/my-sub-path' } as GrafanaConfig,
  getVariablesUrlParams: jest.fn(),
  getTimeRangeForUrl: jest.fn(),
});

const mockReportInteraction = jest.fn();
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: (...args: unknown[]) => mockReportInteraction(...args),
  getTemplateSrv: () => {
    return {
      getVariables: () => [{ id: 'foo', type: 'datasource' }],
      replace: (target: string | undefined, scopedVars?: ScopedVars) =>
        target?.replace(/\$\{(\w+)\}/g, (match, name) => String(scopedVars?.[name]?.value ?? match)) ?? '',
    };
  },
  // Lets a test make the data source list fail to load. The real hook still runs, to keep the hook order.
  useDataSourceInstanceList: (...args: Parameters<typeof useDataSourceInstanceList>) => {
    const result = jest.requireActual('@grafana/runtime').useDataSourceInstanceList(...args);
    if (mockListPending) {
      return { isLoading: true, items: [] };
    }
    return mockListError ? { isLoading: false, error: mockListError, items: [] } : result;
  },
  // Lets a test hold the current data source lookup in a loading or failed state
  useDataSourceInstanceListItem: (...args: Parameters<typeof useDataSourceInstanceListItem>) => {
    const result = jest.requireActual('@grafana/runtime').useDataSourceInstanceListItem(...args);
    return mockCurrentLookup ?? result;
  },
}));

const pushRecentlyUsedDataSourceMock = jest.fn();
jest.mock('../../hooks', () => {
  const actual = jest.requireActual('../../hooks');
  return {
    ...actual,
    useRecentlyUsedDataSources: () => [[mockDS2.name], pushRecentlyUsedDataSourceMock],
  };
});

beforeAll(() => {
  window.HTMLElement.prototype.scrollIntoView = jest.fn();
  mockBoundingClientRect();
});

/** Lets the async data source list load, so its state update lands inside the test */
async function flushListLoad() {
  await act(async () => {});
}

/** What the picker hands to onChange: the list item, without the instance settings */
function toListItem({ uid, type, name, meta }: DataSourceInstanceSettings) {
  return { uid, type, name, meta };
}

let mockListError: Error | undefined;
let mockListPending = false;
let mockCurrentLookup: ReturnType<typeof useDataSourceInstanceListItem> | undefined;
let fallbacks: ReturnType<typeof watchDataSourceFallbacks>;
beforeEach(() => {
  seedDataSources(mockDSList, { legacySrv: 'none' });
  fallbacks = watchDataSourceFallbacks();
  mockListError = undefined;
  mockListPending = false;
  mockCurrentLookup = undefined;
});

afterEach(() => {
  fallbacks.expectNoFallbacks(['list']);
});

describe('DataSourcePicker', () => {
  it('should render', async () => {
    expect(() => render(<DataSourcePicker onChange={jest.fn()}></DataSourcePicker>)).not.toThrow();
    await flushListLoad();
  });

  describe('configuration', () => {
    const user = userEvent.setup();

    it('lists only the data sources that match the filter flags, in the dropdown and in the advanced modal', async () => {
      const logsDS = createDS('mock.logs', 4, false);
      logsDS.meta = { ...logsDS.meta, metrics: false, logs: true };
      seedDataSources([mockDS1, logsDS], { legacySrv: 'none' });

      render(
        <ModalsProvider>
          <DataSourcePicker onChange={jest.fn()} current={logsDS.name} logs />
          <ModalRoot />
        </ModalsProvider>
      );

      await user.click(await screen.findByRole('combobox'));
      expect(await screen.findByText(logsDS.name, { selector: 'span' })).toBeInTheDocument();
      expect(screen.queryByText(mockDS1.name, { selector: 'span' })).not.toBeInTheDocument();

      await user.click(screen.getByText('Open advanced data source picker'));
      // The modal's virtualized rows don't render in jsdom here, so assert its count: without the flag it would be 2
      const modalList = await screen.findByTestId(selectors.components.DataSourcePicker.dataSourceList);
      await waitFor(() => expect(within(modalList).getByRole('status')).toHaveTextContent('1 data source found'));
    });

    it('should display the current selected DS in the selector', async () => {
      render(<DataSourcePicker onChange={jest.fn()} current={mockDS2}></DataSourcePicker>);
      expect(await screen.findByAltText(`${mockDS2.meta.name} logo`)).toBeVisible();
      expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute(
        'placeholder',
        mockDS2.name
      );
    });

    it('should show a template variable in `current` by its name, with the logo of the data source it resolves to', async () => {
      render(
        <DataSourcePicker
          onChange={jest.fn()}
          current="${ds}"
          scopedVars={{ ds: { text: mockDS2.name, value: mockDS2.uid } }}
        ></DataSourcePicker>
      );
      expect(await screen.findByAltText(`${mockDS2.meta.name} logo`)).toBeVisible();
      expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute('placeholder', '${ds}');
    });

    it('should show a data source whose name contains `$` as itself, not as a template variable', async () => {
      const dollarDS = createDS('cost $ data', 5, false);
      seedDataSources([...mockDSList, dollarDS], { legacySrv: 'none' });
      const onChange = jest.fn();
      await setupOpenDropdown(user, { onChange, current: dollarDS.name });

      await waitFor(() =>
        expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute(
          'placeholder',
          dollarDS.name
        )
      );
      await user.click(await screen.findByText(dollarDS.name, { selector: 'span' }));
      expect(onChange).not.toHaveBeenCalled();
    });

    it('should not call onChange when the current DS is picked before its lookup resolves', async () => {
      mockCurrentLookup = { isLoading: true };
      const onChange = jest.fn();
      await setupOpenDropdown(user, { onChange, current: mockDS2.uid });

      await user.click(await screen.findByText(mockDS2.name, { selector: 'span' }));
      expect(onChange).not.toHaveBeenCalled();
    });

    it('should pin and keep the current DS when it is passed by name and picked before its lookup resolves', async () => {
      mockCurrentLookup = { isLoading: true };
      const onChange = jest.fn();
      await setupOpenDropdown(user, { onChange, current: mockDS2.name });

      const cards = await screen.findAllByTestId(/^data-testid data source card/);
      expect(await findByText(cards[0], mockDS2.name, { selector: 'span' })).toBeInTheDocument();
      await user.click(cards[0]);
      expect(onChange).not.toHaveBeenCalled();
    });

    it('should use the new current DS while its lookup still holds the previous one', async () => {
      const onChange = jest.fn();
      const { rerender } = render(<DataSourcePicker onChange={onChange} current={mockDS1.uid} />);
      const input = screen.getByTestId(selectors.components.DataSourcePicker.inputV2);
      await waitFor(() => expect(input).toHaveAttribute('placeholder', mockDS1.name));

      // The hook keeps the item of the previous ref while it fetches the new one
      mockCurrentLookup = { isLoading: true, item: toListItem(mockDS1) };
      rerender(<DataSourcePicker onChange={onChange} current={mockDS2.uid} />);
      expect(input).toHaveAttribute('placeholder', mockDS2.name);
      expect(screen.getByAltText(`${mockDS2.meta.name} logo`)).toBeVisible();

      await user.click(input);
      const cards = await screen.findAllByTestId(/^data-testid data source card/);
      expect(await findByText(cards[0], mockDS2.name, { selector: 'span' })).toBeInTheDocument();
      await user.click(cards[0]);
      expect(onChange).not.toHaveBeenCalled();

      await user.click(input);
      await user.click(await screen.findByText(mockDS1.name, { selector: 'span' }));
      expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ uid: mockDS1.uid }));
    });

    it('should keep the previous DS while the lookup runs when the list does not have the new ref', async () => {
      const { rerender } = render(<DataSourcePicker onChange={jest.fn()} current={mockDS1.uid} />);
      const input = screen.getByTestId(selectors.components.DataSourcePicker.inputV2);
      await waitFor(() => expect(input).toHaveAttribute('placeholder', mockDS1.name));

      mockCurrentLookup = { isLoading: true, item: toListItem(mockDS1) };
      rerender(<DataSourcePicker onChange={jest.fn()} current="not-in-the-list" />);

      expect(input).toHaveAttribute('placeholder', mockDS1.name);
      await flushListLoad();
    });

    it('should compare a pick in the advanced modal with the current DS at the time of the click', async () => {
      // Both lookups are pending when the modal opens, so the current DS is only a name then
      mockListPending = true;
      mockCurrentLookup = { isLoading: true };
      const onChange = jest.fn();
      const ui = () => (
        <ModalsProvider>
          <DataSourcePicker onChange={onChange} current={MockDSBuiltIn.name} />
          <ModalRoot />
        </ModalsProvider>
      );
      const { rerender } = render(ui());
      await user.click(screen.getByRole('combobox'));
      await user.click(await screen.findByText('Open advanced data source picker'));
      const modal = await screen.findByRole('dialog', { name: 'Select data source' });

      mockListPending = false;
      mockCurrentLookup = undefined;
      rerender(ui());
      await waitFor(() => expect(screen.getByRole('combobox')).toHaveAttribute('placeholder', MockDSBuiltIn.name));

      // The modal renders the built-in list twice, for the mobile layout
      const [builtIn] = await within(modal).findAllByText(MockDSBuiltIn.name, { selector: 'span' });
      await user.click(builtIn);
      expect(onChange).not.toHaveBeenCalled();
    });

    it('should show a data source named with variable syntax by its exact name', async () => {
      const literalDS = createDS('logs-${stage}-loki', 6, false);
      seedDataSources([...mockDSList, literalDS], { legacySrv: 'none' });
      render(
        <DataSourcePicker
          onChange={jest.fn()}
          current={literalDS.name}
          scopedVars={{ stage: { text: 'prod', value: 'prod' } }}
        />
      );

      expect(await screen.findByAltText(`${literalDS.meta.name} logo`)).toBeVisible();
      expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute(
        'placeholder',
        literalDS.name
      );
    });

    it('should show the ref of the current DS when its lookup fails', async () => {
      mockCurrentLookup = { isLoading: false, error: new Error('lookup failed') };
      render(<DataSourcePicker onChange={jest.fn()} current={mockDS2.uid}></DataSourcePicker>);
      await flushListLoad();

      expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute(
        'placeholder',
        mockDS2.uid
      );
      expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
    });

    it('should show a spinner and no placeholder text while the current DS resolves', async () => {
      render(<DataSourcePicker onChange={jest.fn()} current={mockDS2.name}></DataSourcePicker>);
      const input = screen.getByTestId(selectors.components.DataSourcePicker.inputV2);
      expect(input).toHaveAttribute('placeholder', '');
      expect(screen.getByTestId('Spinner')).toBeInTheDocument();

      await waitFor(() => expect(input).toHaveAttribute('placeholder', mockDS2.name));
      expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
    });

    it('should display the current ds on top', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn(), current: mockDS1.name });
      let cards = await screen.findAllByTestId(/^data-testid data source card/);
      expect(await findByText(cards[0], mockDS1.name, { selector: 'span' })).toBeInTheDocument();

      await setupOpenDropdown(user, { onChange: jest.fn(), current: mockDS2.name });
      cards = await screen.findAllByTestId(/^data-testid data source card/);
      expect(await findByText(cards[0], mockDS2.name, { selector: 'span' })).toBeInTheDocument();
    });

    it('should display the default DS as selected when `current` is not set', async () => {
      seedDataSources([mockDS1, { ...mockDS2, isDefault: true }, MockDSBuiltIn], { legacySrv: 'none' });
      render(<DataSourcePicker onChange={jest.fn()} current={undefined}></DataSourcePicker>);
      expect(await screen.findByAltText(`${mockDS2.meta.name} logo`)).toBeVisible();
      expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute(
        'placeholder',
        mockDS2.name
      );
    });

    it('builds the comparator with the current datasource, recently used uids, and variable uids', async () => {
      const spy = jest.spyOn(utils, 'buildDataSourceComparator');
      await setupOpenDropdown(user, { onChange: jest.fn(), current: mockDS1 });

      expect(spy).toHaveBeenCalled();
      const [passedCurrent, lookups] = spy.mock.lastCall!;
      expect(passedCurrent).toEqual(toListItem(mockDS1));
      expect(Array.from(lookups.recentUidToIndex.keys())).toEqual([mockDS2.name]);
      expect(Array.from(lookups.variableUids)).toEqual(['${foo}']);
    });

    it('should disable the dropdown when `disabled` is true', async () => {
      render(<DataSourcePicker onChange={jest.fn()} disabled></DataSourcePicker>);
      await flushListLoad();
      expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toBeDisabled();
    });

    it('should assign the correct `id` to the input element to pair it with a label', async () => {
      render(<DataSourcePicker onChange={jest.fn()} inputId={'custom.input.id'}></DataSourcePicker>);
      await flushListLoad();
      expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute(
        'id',
        'custom.input.id'
      );
    });

    it('should mark the input as invalid when `invalid` is true', async () => {
      render(<DataSourcePicker onChange={jest.fn()} invalid></DataSourcePicker>);
      await flushListLoad();
      expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute('aria-invalid', 'true');
    });

    it('should show a spinner when `isLoading` is true', async () => {
      render(<DataSourcePicker onChange={jest.fn()} isLoading></DataSourcePicker>);
      await flushListLoad();
      expect(screen.getByTestId('Spinner')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Clear data source' })).not.toBeInTheDocument();
    });

    it('should show a clear button when `onClear` is provided and a data source is selected', async () => {
      const onClear = jest.fn();
      const onChange = jest.fn();
      render(<DataSourcePicker onChange={onChange} onClear={onClear} current={mockDS1.name}></DataSourcePicker>);

      const clearButton = await screen.findByRole('button', { name: 'Clear data source' });
      // The dropdown indicator renders next to the clear button, not replaced by it
      expect(screen.getByTestId('icon-angle-down')).toBeInTheDocument();

      await user.click(clearButton);
      expect(onClear).toHaveBeenCalledTimes(1);
      // Clicking clear should not open the dropdown
      expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute(
        'aria-expanded',
        'false'
      );
    });

    it('should close the dropdown when the clear button is clicked while it is open', async () => {
      const onClear = jest.fn();
      await setupOpenDropdown(user, { onChange: jest.fn(), onClear, current: mockDS1.name });
      expect(await screen.findByText(mockDS1.name, { selector: 'span' })).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: 'Clear data source' }));
      expect(onClear).toHaveBeenCalledTimes(1);
      expect(screen.queryByText(mockDS1.name, { selector: 'span' })).not.toBeInTheDocument();
    });

    it('should not set the default DS when setting `noDefault` to true and `current` is not provided', async () => {
      render(<DataSourcePicker onChange={jest.fn()} current={null} noDefault></DataSourcePicker>);
      await flushListLoad();
      expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute(
        'placeholder',
        'Select data source'
      );
    });
  });

  describe('interactions', () => {
    const user = userEvent.setup();

    it('should open when clicked', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn() });
      expect(await screen.findByText(mockDS1.name, { selector: 'span' })).toBeInTheDocument();
    });

    it('should call onChange when a data source is clicked', async () => {
      const onChange = jest.fn();
      await setupOpenDropdown(user, { onChange });

      await user.click(await screen.findByText(mockDS2.name, { selector: 'span' }));
      expect(onChange.mock.lastCall[0]['name']).toEqual(mockDS2.name);
      expect(screen.queryByText(mockDS1.name, { selector: 'span' })).toBeNull();
    });

    it('should not call onChange when the currently selected data source is clicked', async () => {
      const onChange = jest.fn();
      await setupOpenDropdown(user, { onChange });

      await user.click(await screen.findByText(mockDS1.name, { selector: 'span' }));
      expect(onChange).not.toBeCalled();
    });

    it('should push recently used datasources when a data source is clicked', async () => {
      const onChange = jest.fn();
      await setupOpenDropdown(user, { onChange });

      await user.click(await screen.findByText(mockDS2.name, { selector: 'span' }));
      expect(pushRecentlyUsedDataSourceMock.mock.lastCall[0]).toEqual(toListItem(mockDS2));
    });

    it('should be navigatable by keyboard', async () => {
      const onChange = jest.fn();
      await setupOpenDropdown(user, { onChange });

      await user.keyboard('[ArrowDown]');
      //Arrow down, second item is selected
      const xMockDSElement = getCard(await screen.findByText(mockDS2.name, { selector: 'span' }));
      expect(xMockDSElement?.dataset.selecteditem).toEqual('true');
      let mockDSElement = getCard(await screen.findByText(mockDS1.name, { selector: 'span' }));
      expect(mockDSElement?.dataset.selecteditem).toEqual('false');

      await user.keyboard('[ArrowUp]');
      //Arrow up, first item is selected again
      mockDSElement = getCard(await screen.findByText(mockDS1.name, { selector: 'span' }));
      expect(mockDSElement?.dataset.selecteditem).toEqual('true');

      await user.keyboard('[ArrowDown]');
      await user.keyboard('[Enter]');
      //Arrow down to navigate to xMock, enter to select it. Assert onChange called with correct DS and dropdown closed.
      expect(onChange.mock.lastCall[0]['name']).toEqual(mockDS2.name);
      expect(screen.queryByText(mockDS1.name, { selector: 'span' })).toBeNull();
    });

    it('should announce the keyboard-highlighted item via aria-activedescendant', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn(), current: mockDS1.name });

      const searchBox = screen.getByRole('combobox');
      expect(searchBox).toHaveAttribute('aria-expanded', 'true');

      const activeOption = () => {
        const id = searchBox.getAttribute('aria-activedescendant');
        expect(id).toBeTruthy();
        return document.getElementById(id!);
      };

      // On open, the first item is highlighted
      let option = activeOption();
      expect(option).toHaveAccessibleName(mockDS1.name);
      expect(option).toHaveAttribute('aria-posinset', '1');
      expect(option).toHaveAttribute('aria-setsize', String(mockDSList.length));

      await user.keyboard('[ArrowDown]');
      option = activeOption();
      expect(option).toHaveAccessibleName(mockDS2.name);
      expect(option).toHaveAttribute('aria-posinset', '2');

      // aria-selected marks the current data source, not the keyboard highlight,
      // so it must not have moved with the arrow key
      const selected = screen.getByRole('option', { selected: true });
      expect(selected).toHaveAccessibleName(mockDS1.name);
    });

    it('should show a focus ring on the highlighted item only when the keyboard is used', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn(), current: mockDS1.name });

      const focusRing = { outline: '2px dotted transparent' };
      const searchBox = screen.getByRole('combobox');
      const activeOption = () => document.getElementById(searchBox.getAttribute('aria-activedescendant')!);

      // Opened with the mouse, so the first item has no ring
      expect(activeOption()).toHaveAccessibleName(mockDS1.name);
      expect(activeOption()).not.toHaveStyle(focusRing);

      await user.keyboard('[ArrowDown]');
      expect(activeOption()).toHaveAccessibleName(mockDS2.name);
      expect(activeOption()).toHaveStyle(focusRing);
      expect(screen.getByRole('option', { name: mockDS1.name })).not.toHaveStyle(focusRing);
    });

    it('should show a focus ring on the first item when opened with the keyboard', async () => {
      render(<DataSourcePicker onChange={jest.fn()} current={mockDS1.name} />);

      const searchBox = screen.getByRole('combobox');
      await user.tab();
      await user.keyboard('[ArrowDown]');

      const activeOption = document.getElementById(searchBox.getAttribute('aria-activedescendant')!);
      expect(activeOption).toHaveAccessibleName(mockDS1.name);
      expect(activeOption).toHaveStyle({ outline: '2px dotted transparent' });
    });

    it('should be searchable', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn() });

      await user.keyboard(mockDS2.name); //Search for xMockDS

      expect(screen.queryByText(mockDS1.name, { selector: 'span' })).toBeNull();
      const xMockCard = getCard(await screen.findByText(mockDS2.name, { selector: 'span' }));
      expect(xMockCard).toBeInTheDocument();

      expect(xMockCard?.dataset.selecteditem).toEqual('true'); //The first search result is selected

      await user.keyboard('foobarbaz'); //Search for a DS that should not exist

      expect(await screen.findByText('Configure a new data source')).toBeInTheDocument();
      // It should point to the new data source page including any sub url configured
      expect(screen.getByRole('link')).toHaveAttribute('href', '/my-sub-path/connections/datasources/new');
    });

    it('should open the modal when open advanced is clicked', async () => {
      const props = { onChange: jest.fn(), current: mockDS1.name };
      render(
        <ModalsProvider>
          <DataSourcePicker {...props}></DataSourcePicker>
          <ModalRoot />
        </ModalsProvider>
      );

      const searchBox = await screen.findByRole('combobox');
      expect(searchBox).toBeInTheDocument();
      await user.click(searchBox!);
      await user.click(await screen.findByText('Open advanced data source picker'));
      expect(await screen.findByText('Select data source')); //Data source modal is open
      expect(screen.queryByText('Open advanced data source picker')).toBeNull(); //Drop down is closed
    });

    it('reflects every keystroke in the input value immediately', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn() });

      const input = screen.getByRole('combobox');
      await user.type(input, 'abc');
      expect(input).toHaveValue('abc');
    });

    it('eventually filters the list after the deferred search term resolves', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn() });

      await user.keyboard(mockDS2.name);

      const matchingCard = getCard(await screen.findByText(mockDS2.name, { selector: 'span' }));
      expect(matchingCard).toBeInTheDocument();
      expect(screen.queryByText(mockDS1.name, { selector: 'span' })).toBeNull();
    });

    it('selects the row visible in the filtered list when Enter is pressed after typing', async () => {
      const onChange = jest.fn();
      await setupOpenDropdown(user, { onChange });

      await user.keyboard(mockDS2.name);
      await screen.findByText(mockDS2.name, { selector: 'span' });
      await user.keyboard('{Enter}');

      expect(onChange).toHaveBeenCalledWith(toListItem(mockDS2));
    });
  });

  describe('journey interactions', () => {
    const user = userEvent.setup();

    beforeEach(() => {
      mockReportInteraction.mockClear();
    });

    function silentCalls(name: string) {
      return mockReportInteraction.mock.calls.filter(([event, , options]) => event === name && options?.silent);
    }

    it('reports one open, then the list render, when clicked open', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn() });

      await waitFor(() => expect(silentCalls('dashboards_dspicker_list_rendered')).toHaveLength(1));
      const journeyEvents = mockReportInteraction.mock.calls
        .filter(([, , options]) => options?.silent)
        .map(([event]) => event);
      expect(journeyEvents).toEqual(['dashboards_dspicker_opened', 'dashboards_dspicker_list_rendered']);
      expect(silentCalls('dashboards_dspicker_opened')[0][1]).toEqual({ surface: '', cycle_id: expect.any(String) });
    });

    it('tags every event of an open with the same cycle ID, and a new ID on the next open', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn() });
      await waitFor(() => expect(silentCalls('dashboards_dspicker_list_rendered')).toHaveLength(1));
      await user.keyboard('[Escape]');
      await user.click(screen.getByRole('combobox'));

      const [first, second] = silentCalls('dashboards_dspicker_opened').map(([, props]) => props.cycle_id);
      expect(silentCalls('dashboards_dspicker_list_rendered')[0][1].cycle_id).toBe(first);
      expect(silentCalls('dashboards_dspicker_dismissed')[0][1].cycle_id).toBe(first);
      expect(second).toEqual(expect.any(String));
      expect(second).not.toBe(first);
    });

    it('reports the journey surface when the caller sets one', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn(), journeySurface: 'variable_editor' });

      expect(silentCalls('dashboards_dspicker_opened')[0][1]).toEqual(
        expect.objectContaining({ surface: 'variable_editor' })
      );
    });

    it('reports the list render only after the next animation frames', async () => {
      const frames: FrameRequestCallback[] = [];
      const rafSpy = jest.spyOn(window, 'requestAnimationFrame').mockImplementation((cb) => {
        frames.push(cb);
        return frames.length;
      });
      try {
        await setupOpenDropdown(user, { onChange: jest.fn() });
        await screen.findByText(mockDS1.name, { selector: 'span' });
        expect(silentCalls('dashboards_dspicker_list_rendered')).toHaveLength(0);

        act(() => {
          while (frames.length > 0) {
            frames.shift()!(performance.now());
          }
        });

        expect(silentCalls('dashboards_dspicker_list_rendered')).toHaveLength(1);
      } finally {
        rafSpy.mockRestore();
      }
    });

    it('closes and reports a dismissal when the trigger icon is clicked while open', async () => {
      // jsdom has no PointerEvent, so react-aria would fall back to its mouseup test path, where the click
      // still reaches the trigger and reopens the dropdown. Browsers take the click-capture path, which
      // stops the click before the trigger sees it.
      const hadPointerEvent = 'PointerEvent' in window;
      if (!hadPointerEvent) {
        Object.defineProperty(window, 'PointerEvent', { value: class extends MouseEvent {}, configurable: true });
      }
      try {
        await setupOpenDropdown(user, { onChange: jest.fn() });

        await user.click(screen.getByTestId('icon-search'));

        expect(screen.getByRole('combobox')).toHaveAttribute('aria-expanded', 'false');
        expect(silentCalls('dashboards_dspicker_dismissed')).toHaveLength(1);
        expect(silentCalls('dashboards_dspicker_opened')).toHaveLength(1);
      } finally {
        if (!hadPointerEvent) {
          Reflect.deleteProperty(window, 'PointerEvent');
        }
      }
    });

    it('keeps the dropdown open without a dismissal when the input is clicked while open', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn() });

      await user.click(screen.getByRole('combobox'));

      expect(screen.getByRole('combobox')).toHaveAttribute('aria-expanded', 'true');
      expect(silentCalls('dashboards_dspicker_dismissed')).toHaveLength(0);
      expect(silentCalls('dashboards_dspicker_opened')).toHaveLength(1);
    });

    it('reports the list render as searched when the picker is opened by typing', async () => {
      render(<DataSourcePicker onChange={jest.fn()} />);
      await user.tab();
      await user.keyboard('mock');

      await waitFor(() => expect(silentCalls('dashboards_dspicker_list_rendered')).toHaveLength(1));
      expect(silentCalls('dashboards_dspicker_list_rendered')[0][1]).toEqual(
        expect.objectContaining({ searched: true })
      );
    });

    it('reports an open when opened with the keyboard', async () => {
      render(<DataSourcePicker onChange={jest.fn()} />);
      await user.tab();
      await user.keyboard('[ArrowDown]');

      await screen.findByText(mockDS1.name, { selector: 'span' });
      expect(silentCalls('dashboards_dspicker_opened')).toHaveLength(1);
    });

    it('reports the number of listed data sources, not the number configured', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn(), filter: (ds) => ds.uid === mockDS2.uid });

      await waitFor(() => expect(silentCalls('dashboards_dspicker_list_rendered')).toHaveLength(1));
      expect(silentCalls('dashboards_dspicker_list_rendered')).toEqual([
        [
          'dashboards_dspicker_list_rendered',
          { total_listed: 1, searched: false, cycle_id: expect.any(String) },
          { silent: true },
        ],
      ]);
    });

    it('reports a dismissal when Escape closes the dropdown without a selection', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn() });

      await user.keyboard('[Escape]');

      expect(silentCalls('dashboards_dspicker_dismissed')).toEqual([
        ['dashboards_dspicker_dismissed', { cycle_id: expect.any(String) }, { silent: true }],
      ]);
    });

    it('does not report a dismissal when Escape is pressed on a closed picker', async () => {
      render(<DataSourcePicker onChange={jest.fn()} />);
      await user.tab();
      await user.keyboard('[Escape]');

      expect(silentCalls('dashboards_dspicker_dismissed')).toHaveLength(0);
    });

    it('reports a dismissal with reason unmount when unmounted while open', async () => {
      const { unmount } = render(<DataSourcePicker onChange={jest.fn()} />);
      await user.click(screen.getByRole('combobox'));
      await screen.findByText(mockDS1.name, { selector: 'span' });

      unmount();

      expect(silentCalls('dashboards_dspicker_dismissed')).toEqual([
        ['dashboards_dspicker_dismissed', { reason: 'unmount', cycle_id: expect.any(String) }, { silent: true }],
      ]);
    });

    it('does not report a dismissal when handing off to the advanced modal', async () => {
      render(
        <ModalsProvider>
          <DataSourcePicker onChange={jest.fn()} current={mockDS1.name} />
          <ModalRoot />
        </ModalsProvider>
      );
      await user.click(await screen.findByRole('combobox'));
      await user.click(await screen.findByText('Open advanced data source picker'));

      expect(await screen.findByText('Select data source')).toBeInTheDocument();
      expect(silentCalls('dashboards_dspicker_dismissed')).toHaveLength(0);
    });

    it('reports a reselection with the open cycle ID when the current data source is picked in the advanced modal', async () => {
      render(
        <ModalsProvider>
          <DataSourcePicker onChange={jest.fn()} current={MockDSBuiltIn.name} />
          <ModalRoot />
        </ModalsProvider>
      );
      await user.click(await screen.findByRole('combobox'));
      await user.click(await screen.findByText('Open advanced data source picker'));
      const modal = await screen.findByRole('dialog', { name: 'Select data source' });
      // The modal renders the built-in list twice, for the mobile layout
      const [builtIn] = await within(modal).findAllByText(MockDSBuiltIn.name, { selector: 'span' });
      await user.click(builtIn);

      const cycleId = silentCalls('dashboards_dspicker_opened')[0][1].cycle_id;
      expect(silentCalls('dashboards_dspicker_current_reselected')).toEqual([
        [
          'dashboards_dspicker_current_reselected',
          { ds_type: MockDSBuiltIn.type, cycle_id: cycleId },
          { silent: true },
        ],
      ]);
    });

    it('sends a pending search before the dismissal when the dropdown closes', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn() });

      await user.keyboard('prom');
      await user.keyboard('[Escape]');

      const events = mockReportInteraction.mock.calls.map(([event, props]) => `${event}:${props?.item ?? ''}`);
      expect(events.indexOf('dashboards_dspicker_clicked:search')).toBeGreaterThan(-1);
      expect(events.indexOf('dashboards_dspicker_clicked:search')).toBeLessThan(
        events.indexOf('dashboards_dspicker_dismissed:')
      );
    });

    it('does not report anything for Escape on a closed picker after the advanced modal was dismissed', async () => {
      render(
        <ModalsProvider>
          <DataSourcePicker onChange={jest.fn()} current={mockDS1.name} />
          <ModalRoot />
        </ModalsProvider>
      );
      await user.click(await screen.findByRole('combobox'));
      await user.click(await screen.findByText('Open advanced data source picker'));
      await user.keyboard('[Escape]');
      await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Select data source' })).not.toBeInTheDocument());

      act(() => screen.getByRole('combobox').focus());
      await user.keyboard('[Escape]');

      expect(silentCalls('dashboards_dspicker_dismissed')).toHaveLength(0);
    });

    it('reports the selection before calling onChange', async () => {
      const onChange = jest.fn(() => {
        expect(mockReportInteraction).toHaveBeenCalledWith(
          'dashboards_dspicker_clicked',
          expect.objectContaining({ item: 'select_ds' })
        );
      });
      await setupOpenDropdown(user, { onChange });

      await user.click(await screen.findByText(mockDS2.name, { selector: 'span' }));

      expect(onChange).toHaveBeenCalled();
    });

    it('does not report a dismissal when a data source is selected', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn() });

      await user.click(await screen.findByText(mockDS2.name, { selector: 'span' }));

      expect(silentCalls('dashboards_dspicker_dismissed')).toHaveLength(0);
      expect(mockReportInteraction).toHaveBeenCalledWith(
        'dashboards_dspicker_clicked',
        expect.objectContaining({ item: 'select_ds', ds_type: mockDS2.type })
      );
    });

    it('reports a reselection when the current data source is clicked', async () => {
      await setupOpenDropdown(user, { onChange: jest.fn() });

      await user.click(await screen.findByText(mockDS1.name, { selector: 'span' }));

      expect(silentCalls('dashboards_dspicker_current_reselected')).toEqual([
        [
          'dashboards_dspicker_current_reselected',
          { ds_type: mockDS1.type, cycle_id: expect.any(String) },
          { silent: true },
        ],
      ]);
    });
  });

  describe('search result announcements', () => {
    // Fake timers so the tests don't sit through the live region's real debounce
    let fakeTimerUser: UserEvent;

    beforeEach(() => {
      fakeTimerUser = userEvent.setup({ delay: null });
      jest.useFakeTimers();
    });

    afterEach(() => {
      jest.useRealTimers();
    });

    it('should announce the number of search results', async () => {
      await setupOpenDropdown(fakeTimerUser, { onChange: jest.fn() });

      await fakeTimerUser.keyboard(mockDS1.name); //Search for a term matching a single data source
      act(() => {
        jest.advanceTimersByTime(500);
      });
      expect(screen.getByRole('status')).toHaveTextContent('1 data source found');

      await fakeTimerUser.keyboard('foobarbaz'); //Search for a DS that should not exist
      act(() => {
        jest.advanceTimersByTime(500);
      });
      expect(screen.getByRole('status')).toHaveTextContent('No data sources found');
    });
  });

  // fireEvent is synchronous, so these interactions happen before the async data source list resolves
  describe('while the data source list loads', () => {
    beforeEach(() => {
      mockReportInteraction.mockClear();
    });

    function openBeforeListLoads() {
      fireEvent.click(screen.getByRole('combobox'));
    }

    it('shows a spinner instead of the empty state, then the data sources', async () => {
      render(<DataSourcePicker onChange={jest.fn()} />);
      openBeforeListLoads();

      const list = screen.getByTestId(selectors.components.DataSourcePicker.dataSourceList);
      expect(within(list).getByTestId('Spinner')).toBeInTheDocument();
      expect(within(list).queryByText('No data sources found')).not.toBeInTheDocument();

      expect(await screen.findByText(mockDS2.name, { selector: 'span' })).toBeInTheDocument();
      expect(within(list).queryByTestId('Spinner')).not.toBeInTheDocument();
    });

    it('reports the open with the configured count once the list has loaded', async () => {
      render(<DataSourcePicker onChange={jest.fn()} />);
      openBeforeListLoads();

      const openCalls = () =>
        mockReportInteraction.mock.calls.filter(([, props]) => props?.item === INTERACTION_ITEM.OPEN_DROPDOWN);
      await waitFor(() => expect(openCalls()).toHaveLength(1));
      expect(openCalls()[0][1]).toMatchObject({ total_configured: 3 });
    });

    it('reports the list render with the loaded count, not for the spinner', async () => {
      render(<DataSourcePicker onChange={jest.fn()} />);
      openBeforeListLoads();

      const renderedCalls = () =>
        mockReportInteraction.mock.calls.filter(([event]) => event === 'dashboards_dspicker_list_rendered');
      await waitFor(() => expect(renderedCalls()).toHaveLength(1));
      expect(renderedCalls()[0][1]).toMatchObject({ total_listed: 3 });
    });

    it('shows an error instead of the empty state when the list fails to load', async () => {
      mockListError = new Error('boom');
      render(<DataSourcePicker onChange={jest.fn()} />);
      openBeforeListLoads();

      const list = screen.getByTestId(selectors.components.DataSourcePicker.dataSourceList);
      expect(within(list).getByRole('alert')).toHaveTextContent("Couldn't load data sources");
      expect(within(list).queryByText('No data sources found')).not.toBeInTheDocument();
      expect(within(list).queryByText('Configure a new data source')).not.toBeInTheDocument();
      await flushListLoad();
    });

    it('does not report the list render when the list fails to load', async () => {
      mockListError = new Error('boom');
      render(<DataSourcePicker onChange={jest.fn()} />);
      openBeforeListLoads();
      await flushListLoad();

      // The open is reported, so the render report had its frames to run
      await waitFor(() =>
        expect(mockReportInteraction).toHaveBeenCalledWith(
          'dashboards_dspicker_clicked',
          expect.objectContaining({ item: INTERACTION_ITEM.OPEN_DROPDOWN })
        )
      );
      await act(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      expect(
        mockReportInteraction.mock.calls.filter(([event]) => event === 'dashboards_dspicker_list_rendered')
      ).toEqual([]);
    });

    it('lets an advanced modal opened before the list has loaded fetch its own list', async () => {
      render(
        <ModalsProvider>
          <DataSourcePicker onChange={jest.fn()} />
          <ModalRoot />
        </ModalsProvider>
      );
      openBeforeListLoads();
      fireEvent.click(screen.getByText('Open advanced data source picker'));

      const modalList = await screen.findByTestId(selectors.components.DataSourcePicker.dataSourceList);
      // The built-in data source is listed apart, so the main list holds the other two
      await waitFor(() => expect(within(modalList).getByRole('status')).toHaveTextContent('2 data sources found'));
    });
  });
});

function getCard(element: HTMLElement) {
  return element.parentElement?.parentElement?.parentElement?.parentElement;
}
