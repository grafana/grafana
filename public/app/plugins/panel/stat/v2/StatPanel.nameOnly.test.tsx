import { render, screen, within } from '@testing-library/react';

import {
  type DataFrame,
  type FieldConfigSource,
  FieldType,
  LoadingState,
  makeTimeRange,
  toDataFrame,
  VizOrientation,
} from '@grafana/data';
import { BigValueGraphMode, BigValueTextMode } from '@grafana/schema';

import { getPanelProps } from '../../test-utils';
import { defaultOptions } from '../panelcfg.gen';

import { StatPanel } from './StatPanel';
import { getNameFontSize } from './layout/nameLayout';
import { type StatV2Options } from './types';

jest.mock('./layout/nameLayout', () => {
  const actual = jest.requireActual('./layout/nameLayout');
  return { ...actual, getNameFontSize: jest.fn(actual.getNameFontSize) };
});

const { Area, None } = BigValueGraphMode;
const timeRange = makeTimeRange('2026-01-01T00:00:00Z', '2026-01-01T06:00:00Z');
const from = timeRange.from.valueOf();

function makeFrame(name: string, values: number[]): DataFrame {
  return toDataFrame({
    fields: [
      { name: 'time', type: FieldType.time, values: values.map((_, i) => from + i * 60_000) },
      { name, type: FieldType.number, values, config: { unit: 'areaM2' } },
    ],
  });
}

function makeServers(count: number, values: number[]): DataFrame[] {
  return Array.from({ length: count }, (_, i) => makeFrame(`Backend-ops-0${i + 1}`, values));
}

const servers = [makeFrame('Backend-ops-01', [10, 43.3]), makeFrame('Backend-ops-02', [10, 22.7])];

function renderPanel(options: Partial<StatV2Options>, series: DataFrame[] = servers, height = 292) {
  const props = getPanelProps<StatV2Options>(
    {
      ...defaultOptions,
      reduceOptions: { calcs: ['lastNotNull'], values: false },
      orientation: VizOrientation.Horizontal,
      textMode: BigValueTextMode.Name,
      ...options,
    } as StatV2Options,
    {
      width: 352,
      height,
      timeRange,
      timeZone: 'utc',
      data: { state: LoadingState.Done, series, timeRange },
      fieldConfig: { defaults: {}, overrides: [] } as FieldConfigSource,
      replaceVariables: (v: string) => v,
    }
  );
  return render(<StatPanel {...props} />);
}

function getCells(container: HTMLElement) {
  return Array.from(container.querySelectorAll<HTMLElement>('[data-layout]'));
}

describe('StatPanel v2 saved with the v1 name text mode', () => {
  it('shows the names, with each value in the tooltip', () => {
    renderPanel({});

    expect(screen.getByText('Backend-ops-01')).toBeInTheDocument();
    expect(screen.getByText('Backend-ops-02')).toBeInTheDocument();
    expect(screen.getByTitle('Backend-ops-01 43.3 m²')).toBeInTheDocument();
    expect(screen.getByTitle('Backend-ops-02 22.7 m²')).toBeInTheDocument();
    expect(screen.queryByText('43.3')).not.toBeInTheDocument();
    expect(screen.queryByText('22.7')).not.toBeInTheDocument();
  });

  it('shows the value on the name of a linked cell without hiding the title of the link', () => {
    const linked = makeFrame('Backend-ops-01', [10, 43.3]);
    const [, field] = linked.fields;
    field.config.links = [{ title: 'Open server', url: '/d/server' }];
    field.getLinks = () => [{ title: 'Open server', href: '/d/server', target: undefined, origin: field }];
    renderPanel({}, [linked]);

    expect(screen.getByTitle('Open server')).toContainElement(screen.getByTitle('Backend-ops-01 43.3 m²'));
  });

  it('keeps the percent change out of the tooltip of the name', () => {
    renderPanel({ showPercentChange: true }, [makeFrame('Backend-ops-01', [10, 15])]);

    expect(screen.getByTitle('Backend-ops-01 15 m²')).toBeInTheDocument();
    expect(screen.getByTestId('stat-comparison-badge')).toHaveTextContent('50%');
    expect(screen.getByTestId('stat-comparison-badge').closest('[title]')).toBeNull();
  });

  it('shows the value below the name once Show value is on', () => {
    renderPanel({ showValue: true });

    expect(screen.getByText('Backend-ops-01')).toBeInTheDocument();
    expect(screen.getByText('43.3')).toBeInTheDocument();
  });

  it('shows the value when the label is hidden, so the cell is not empty', () => {
    renderPanel({ showLabel: false });

    expect(screen.getByText('43.3')).toBeInTheDocument();
    expect(screen.queryByText('Backend-ops-01')).not.toBeInTheDocument();
  });

  it('says there is no data, even with a custom label', () => {
    renderPanel({ labelText: 'Servers' }, []);

    expect(screen.getByText('No data')).toBeInTheDocument();
  });

  it('fits seven names and their change in the panel when no size was saved', () => {
    const { container } = renderPanel({ showPercentChange: true }, makeServers(7, [10, 15]), 164);

    expect(getCells(container).map((cell) => cell.style.height)).toEqual(Array(7).fill('41px'));
    expect(screen.getAllByTestId('stat-comparison-badge')).toHaveLength(7);
    expect(screen.queryByText('over 6h')).not.toBeInTheDocument();
  });

  it('keeps the tall layout, chart axes and comparison period of a large panel', () => {
    const { container } = renderPanel({ size: 'large', layout: 'tall', graphMode: Area, comparison: 'full' }, [
      makeFrame('Backend-ops-01', [10, 15]),
    ]);
    const [cell] = getCells(container);
    const chart = within(cell).getByTestId('stat-chart');

    expect(cell).toHaveAttribute('data-layout', 'tall');
    expect(within(cell).getByTitle('Backend-ops-01 15 m²')).toHaveTextContent('Backend-ops-01');
    expect(within(cell).getByText('over 6h')).toBeInTheDocument();
    expect(within(chart).getByText('Jan 1, 00:00')).toBeInTheDocument();
    expect(within(chart).getByText('Jan 1, 06:00')).toBeInTheDocument();
  });

  it('stacks the series of a large, tall panel', () => {
    const { container } = renderPanel({ size: 'large', layout: 'tall', graphMode: Area, comparison: 'full' });

    expect(getCells(container).map((cell) => cell.style.width)).toEqual(['352px', '352px']);
    expect(screen.getAllByTestId('stat-chart')).toHaveLength(2);
    expect(screen.getAllByText('over 6h')).toHaveLength(2);
  });

  it.each<{ options: Partial<StatV2Options>; points: number[]; height: string }>([
    { options: { graphMode: Area, comparison: 'full' }, points: [10, 15], height: '24px' },
    { options: { size: 'medium', graphMode: None }, points: [10, 15], height: '32px' },
    { options: { size: 'medium', graphMode: None, comparison: 'full' }, points: [10, 15], height: '54px' },
    { options: { size: 'medium', graphMode: Area, comparison: 'full' }, points: [10, 15], height: '128px' },
    { options: { size: 'medium', graphMode: Area, comparison: 'full' }, points: [15], height: '32px' },
    { options: { size: 'large', graphMode: None, comparison: 'full' }, points: [10, 15], height: '56px' },
    { options: { size: 'large', layout: 'tall', graphMode: Area }, points: [10, 15], height: '140px' },
  ])('scrolls once the rows reach $height for $options with $points', ({ options, points, height }) => {
    const { container } = renderPanel(options, makeServers(9, points), 90);

    expect(getCells(container).map((cell) => cell.style.height)).toEqual(Array(9).fill(height));
  });

  it('keeps the rows of a table compact, which have no chart or comparison', () => {
    const { container } = renderPanel(
      { size: 'medium', graphMode: Area, comparison: 'full', reduceOptions: { calcs: [], values: true } },
      [makeFrame('Backend-ops-01', [1, 2, 3, 4, 5, 6])],
      60
    );

    expect(getCells(container).map((cell) => cell.style.height)).toEqual(Array(6).fill('32px'));
  });

  it.each<{ options: Partial<StatV2Options>; points: number[]; cell: Parameters<typeof getNameFontSize>[1] }>([
    {
      options: { graphMode: Area },
      points: [10, 15],
      cell: { size: 'small', height: 292, hasChart: true, hasComparison: false },
    },
    {
      options: { graphMode: Area, comparison: 'full' },
      points: [15],
      cell: { size: 'small', height: 292, hasChart: false, hasComparison: false },
    },
    {
      options: { size: 'large', graphMode: None, comparison: 'full' },
      points: [10, 15],
      cell: { size: 'large', height: 292, hasChart: false, hasComparison: true },
    },
    {
      options: { size: 'large', layout: 'tall', graphMode: Area, comparison: 'full' },
      points: [10, 15],
      cell: { size: 'large', height: 120, hasChart: true, hasComparison: true },
    },
    {
      options: { size: 'large', layout: 'tall', graphMode: Area, comparison: 'full' },
      points: [10, 15],
      cell: { size: 'large', height: 119, hasChart: false, hasComparison: true },
    },
    {
      options: { graphMode: Area },
      points: [10, 15],
      cell: { size: 'small', height: 50, hasChart: true, hasComparison: false },
    },
  ])('fits the name to what $options with $points leaves in $cell.height pixels', ({ options, points, cell }) => {
    renderPanel(options, [makeFrame('Backend-ops-01', points)], cell.height);

    expect(getNameFontSize).toHaveBeenLastCalledWith('Backend-ops-01', cell);
  });
});
