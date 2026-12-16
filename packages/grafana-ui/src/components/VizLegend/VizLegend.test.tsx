import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { EventBusSrv } from '@grafana/data';
import { LegendDisplayMode } from '@grafana/schema';

import { PanelContextProvider, SeriesVisibilityChangeMode } from '../PanelChrome';

import { VizLegend } from './VizLegend';
import { SeriesVisibilityChangeBehavior, type VizLegendItem } from './types';

function makeItem(label: string, overrides: Partial<VizLegendItem> = {}): VizLegendItem {
  return { label, color: 'red', yAxis: 1, ...overrides };
}

function renderWithContext(ui: React.ReactElement, contextOverrides: Record<string, unknown> = {}) {
  const eventBus = new EventBusSrv();
  const context = { eventsScope: 'global' as const, eventBus, ...contextOverrides };
  return { ...render(<PanelContextProvider value={context}>{ui}</PanelContextProvider>), eventBus };
}

const legendButton = (name: string) => screen.getByRole('button', { name });

describe('VizLegend', () => {
  describe('display modes', () => {
    it('renders list items for List mode', () => {
      renderWithContext(
        <VizLegend displayMode={LegendDisplayMode.List} items={[makeItem('A'), makeItem('B')]} placement="bottom" />
      );
      expect(screen.getByText('A')).toBeInTheDocument();
      expect(screen.getByText('B')).toBeInTheDocument();
    });

    it('renders a table for Table mode', () => {
      renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.Table}
          items={[makeItem('A', { getDisplayValues: () => [{ numeric: 10, text: '10', title: 'min' }] })]}
          placement="bottom"
          isSortable
        />
      );
      expect(screen.getByRole('table')).toBeInTheDocument();
    });
  });

  describe('list mode - threshold and mapping items', () => {
    const thresholds = [makeItem('Low', { color: 'green' }), makeItem('High', { color: 'red' })];
    const mappings = [makeItem('Mapped A', { color: 'blue' })];

    it('renders threshold items instead of regular items when thresholds > 1', () => {
      renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.List}
          items={[makeItem('Regular')]}
          thresholdItems={thresholds}
          placement="bottom"
        />
      );
      expect(screen.queryByText('Regular')).not.toBeInTheDocument();
      expect(screen.getByText('Low')).toBeInTheDocument();
      expect(screen.getByText('High')).toBeInTheDocument();
    });

    it('ignores thresholds when only one threshold item exists', () => {
      renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.List}
          items={[makeItem('Regular')]}
          thresholdItems={[makeItem('Only')]}
          placement="bottom"
        />
      );
      expect(screen.getByText('Regular')).toBeInTheDocument();
      expect(screen.queryByText('Only')).not.toBeInTheDocument();
    });

    it('renders mapping items alongside regular items based on series count', () => {
      const { unmount } = renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.List}
          items={[makeItem('Solo')]}
          mappingItems={mappings}
          placement="bottom"
        />
      );
      expect(screen.getByText('Mapped A')).toBeInTheDocument();
      unmount();

      renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.List}
          items={[makeItem('S1'), makeItem('S2')]}
          mappingItems={mappings}
          placement="bottom"
        />
      );
      expect(screen.getByText('S1')).toBeInTheDocument();
      expect(screen.getByText('S2')).toBeInTheDocument();
      expect(screen.getByText('Mapped A')).toBeInTheDocument();
    });
  });

  describe('series visibility', () => {
    it('uses ToggleSelection on plain click, AppendToSelection with ctrl (Isolate behavior)', async () => {
      const user = userEvent.setup();
      const onToggleSeriesVisibility = jest.fn();
      renderWithContext(<VizLegend displayMode={LegendDisplayMode.List} items={[makeItem('A')]} placement="bottom" />, {
        onToggleSeriesVisibility,
      });

      await user.click(legendButton('A'));
      expect(onToggleSeriesVisibility).toHaveBeenCalledWith('A', SeriesVisibilityChangeMode.ToggleSelection);

      onToggleSeriesVisibility.mockClear();
      await user.keyboard('{Control>}');
      await user.click(legendButton('A'));
      await user.keyboard('{/Control}');
      expect(onToggleSeriesVisibility).toHaveBeenCalledWith('A', SeriesVisibilityChangeMode.AppendToSelection);
    });

    it('always uses AppendToSelection for Hide behavior', async () => {
      const onToggleSeriesVisibility = jest.fn();
      renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.List}
          items={[makeItem('A')]}
          placement="bottom"
          seriesVisibilityChangeBehavior={SeriesVisibilityChangeBehavior.Hide}
        />,
        { onToggleSeriesVisibility }
      );
      await userEvent.click(legendButton('A'));
      expect(onToggleSeriesVisibility).toHaveBeenCalledWith('A', SeriesVisibilityChangeMode.AppendToSelection);
    });

    it('prefers fieldName over label for visibility toggle', async () => {
      const onToggleSeriesVisibility = jest.fn();
      renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.List}
          items={[makeItem('Label', { fieldName: 'field' })]}
          placement="bottom"
        />,
        { onToggleSeriesVisibility }
      );
      await userEvent.click(legendButton('Label'));
      expect(onToggleSeriesVisibility).toHaveBeenCalledWith('field', expect.any(String));
    });

    it('calls both onLabelClick and onToggleSeriesVisibility', async () => {
      const onLabelClick = jest.fn();
      const onToggleSeriesVisibility = jest.fn();
      renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.List}
          items={[makeItem('A')]}
          placement="bottom"
          onLabelClick={onLabelClick}
        />,
        { onToggleSeriesVisibility }
      );
      await userEvent.click(legendButton('A'));
      expect(onLabelClick).toHaveBeenCalledTimes(1);
      expect(onToggleSeriesVisibility).toHaveBeenCalledTimes(1);
    });
  });

  describe('hover events', () => {
    it('publishes DataHoverEvent and DataHoverClearEvent via eventBus', async () => {
      const { eventBus } = renderWithContext(
        <VizLegend displayMode={LegendDisplayMode.List} items={[makeItem('A')]} placement="bottom" />
      );
      const publishSpy = jest.spyOn(eventBus, 'publish');

      const button = legendButton('A');
      await userEvent.hover(button);
      expect(publishSpy).toHaveBeenCalledWith(
        expect.objectContaining({ type: 'data-hover', payload: expect.objectContaining({ dataId: 'A' }) })
      );

      await userEvent.unhover(button);
      expect(publishSpy).toHaveBeenCalledWith(
        expect.objectContaining({ type: 'data-hover-clear', payload: expect.objectContaining({ dataId: 'A' }) })
      );
    });
  });

  const sortableItems = [
    makeItem('B', { getDisplayValues: () => [{ numeric: 5, text: '5', title: 'Mean' }] }),
    makeItem('A', { getDisplayValues: () => [{ numeric: 20, text: '20', title: 'Mean' }] }),
    makeItem('C', { getDisplayValues: () => [{ numeric: 1, text: '1', title: 'Mean' }] }),
  ];

  const renderedLabels = () => screen.getAllByRole('button').map((button) => button.textContent?.trim());

  describe('table mode sorting', () => {
    const tableItem = makeItem('A', { getDisplayValues: () => [{ numeric: 1, text: '1', title: 'min' }] });

    it.each([
      { sortBy: 'Name', sortDesc: false, expected: ['A', 'B', 'C'] },
      { sortBy: 'Name', sortDesc: true, expected: ['C', 'B', 'A'] },
      { sortBy: 'Mean', sortDesc: false, expected: ['C', 'B', 'A'] },
    ])('orders rows by $sortBy (desc: $sortDesc)', ({ sortBy, sortDesc, expected }) => {
      renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.Table}
          items={sortableItems}
          placement="bottom"
          sortBy={sortBy}
          sortDesc={sortDesc}
          isSortable
        />
      );
      expect(renderedLabels()).toEqual(expected);
    });

    it('calls onToggleSort prop when provided', async () => {
      const onToggleSort = jest.fn();
      renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.Table}
          items={[tableItem]}
          placement="bottom"
          onToggleSort={onToggleSort}
          isSortable
        />
      );
      await userEvent.click(screen.getByText('min'));
      expect(onToggleSort).toHaveBeenCalledWith('min');
    });

    it('calls onToggleLegendSort from context when onToggleSort prop is not provided', async () => {
      const onToggleLegendSort = jest.fn();
      renderWithContext(
        <VizLegend displayMode={LegendDisplayMode.Table} items={[tableItem]} placement="bottom" isSortable />,
        { onToggleLegendSort }
      );
      await userEvent.click(screen.getByText('min'));
      expect(onToggleLegendSort).toHaveBeenCalledWith('min');
    });
  });

  describe('list mode sorting', () => {
    it.each([
      { sortBy: undefined, sortDesc: false, expected: ['B', 'A', 'C'] },
      { sortBy: 'Name', sortDesc: false, expected: ['A', 'B', 'C'] },
      { sortBy: 'Mean', sortDesc: false, expected: ['C', 'B', 'A'] },
      { sortBy: 'Mean', sortDesc: true, expected: ['A', 'B', 'C'] },
    ])('orders items by $sortBy (desc: $sortDesc)', ({ sortBy, sortDesc, expected }) => {
      renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.List}
          items={sortableItems}
          placement="right"
          sortBy={sortBy}
          sortDesc={sortDesc}
        />
      );
      expect(renderedLabels()).toEqual(expected);
    });

    it('applies the sort before the limit so the top items are shown', () => {
      renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.List}
          items={sortableItems}
          placement="right"
          sortBy="Mean"
          sortDesc
          limit={1}
        />
      );
      expect(screen.getByText('A')).toBeInTheDocument();
      expect(screen.queryByText('B')).not.toBeInTheDocument();
      expect(screen.queryByText('C')).not.toBeInTheDocument();
    });

    it('keeps threshold items in step order', () => {
      renderWithContext(
        <VizLegend
          displayMode={LegendDisplayMode.List}
          items={sortableItems}
          thresholdItems={[makeItem('< 80'), makeItem('90+'), makeItem('80+')]}
          placement="right"
          sortBy="Name"
        />
      );
      expect(renderedLabels()).toEqual(['< 80', '90+', '80+']);
    });

    it('does not reorder the caller-owned items array', () => {
      const input = [...sortableItems];
      renderWithContext(
        <VizLegend displayMode={LegendDisplayMode.List} items={input} placement="right" sortBy="Name" />
      );
      expect(input.map((i) => i.label)).toEqual(['B', 'A', 'C']);
    });
  });

  describe('right placement and the lg breakpoint', () => {
    afterEach(() => {
      Object.defineProperty(document.body, 'clientWidth', { value: 0, configurable: true });
    });

    it.each([
      { clientWidth: 2000, display: 'block' },
      { clientWidth: 100, display: 'inline-block' },
    ])('draws $display entries at a body width of $clientWidth', ({ clientWidth, display }) => {
      Object.defineProperty(document.body, 'clientWidth', { value: clientWidth, configurable: true });
      renderWithContext(<VizLegend displayMode={LegendDisplayMode.List} items={[makeItem('A')]} placement="right" />);
      expect(screen.getByRole('listitem')).toHaveStyle({ display });
    });
  });
});
