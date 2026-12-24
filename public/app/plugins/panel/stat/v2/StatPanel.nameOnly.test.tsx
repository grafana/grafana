import { render, screen } from '@testing-library/react';

import {
  type DataFrame,
  type FieldConfigSource,
  FieldType,
  LoadingState,
  getDefaultTimeRange,
  toDataFrame,
  VizOrientation,
} from '@grafana/data';
import { BigValueGraphMode, BigValueTextMode } from '@grafana/schema';

import { getPanelProps } from '../../test-utils';
import { defaultOptions } from '../panelcfg.gen';

import { StatPanel } from './StatPanel';
import { getNameFontSize } from './layout/nameFontSize';
import { type StatV2Options } from './types';

jest.mock('./layout/nameFontSize', () => {
  const actual = jest.requireActual('./layout/nameFontSize');
  return { ...actual, getNameFontSize: jest.fn(actual.getNameFontSize) };
});

function makeFrame(name: string, values: number[]): DataFrame {
  return toDataFrame({
    fields: [
      { name: 'time', type: FieldType.time, values: values.map((_, i) => i) },
      { name, type: FieldType.number, values, config: { unit: 'areaM2' } },
    ],
  });
}

const servers = [makeFrame('Backend-ops-01', [10, 43.3]), makeFrame('Backend-ops-02', [10, 22.7])];

function renderPanel(options: Partial<StatV2Options>, series: DataFrame[] = servers, height = 292) {
  const props = getPanelProps<StatV2Options>(
    {
      ...defaultOptions,
      reduceOptions: { calcs: ['lastNotNull'], values: false },
      orientation: VizOrientation.Horizontal,
      textMode: BigValueTextMode.Name,
      size: 'small',
      ...options,
    } as StatV2Options,
    {
      width: 352,
      height,
      data: { state: LoadingState.Done, series, timeRange: getDefaultTimeRange() },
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

  it('keeps the percent change beside the name and out of its tooltip', () => {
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

  it('fits seven names in the panel without scrolling', () => {
    const seven = [1, 2, 3, 4, 5, 6, 7].map((i) => makeFrame(`Backend-ops-0${i}`, [i]));
    const { container } = renderPanel({}, seven, 164);

    expect(getCells(container).map((cell) => cell.style.height)).toEqual(Array(7).fill('41px'));
  });

  it.each([
    ['leaves room for the chart of a series', [10, 43.3], true],
    ['uses the whole cell when there is only one point and so no chart', [43.3], false],
  ])('%s', (_, values, hasChart) => {
    renderPanel({ graphMode: BigValueGraphMode.Area }, [makeFrame('Backend-ops-01', values)]);

    expect(getNameFontSize).toHaveBeenLastCalledWith('Backend-ops-01', 292, hasChart);
  });

  it('ignores a saved size and layout, which only arrange a value', () => {
    const { container } = renderPanel({ size: 'large', layout: 'tall' });

    expect(getCells(container).map((cell) => cell.style.width)).toEqual(['176px', '176px']);
  });
});
