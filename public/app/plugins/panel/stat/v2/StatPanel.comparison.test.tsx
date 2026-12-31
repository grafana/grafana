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

import { getPanelProps } from '../../test-utils';
import { defaultOptions } from '../panelcfg.gen';

import { StatPanel } from './StatPanel';
import * as comparisonInput from './comparison/getComparisonInput';
import { type StatV2Options } from './types';

jest.mock('./comparison/getComparisonInput', () => makeSpyable('./comparison/getComparisonInput'));

function makeFrame(values: number[]): DataFrame {
  return toDataFrame({
    fields: [
      { name: 'time', type: FieldType.time, values: [1, 2, 3], config: {} },
      { name: 'value', type: FieldType.number, values, config: {} },
    ],
  });
}

function getPanel(options: Partial<StatV2Options>, series = [makeFrame([10, 20, 30])]) {
  const props = getPanelProps<StatV2Options>(
    {
      ...defaultOptions,
      reduceOptions: { calcs: ['lastNotNull'], values: false },
      orientation: VizOrientation.Auto,
      text: {},
      ...options,
    } as StatV2Options,
    {
      data: { state: LoadingState.Done, series, timeRange: getDefaultTimeRange() },
      fieldConfig: { defaults: {}, overrides: [] } as FieldConfigSource,
      replaceVariables: (v: string) => v,
    }
  );
  return <StatPanel {...props} />;
}

const renderPanel = (...args: Parameters<typeof getPanel>) => render(getPanel(...args));

afterEach(() => jest.restoreAllMocks());

describe('StatPanel v2 comparison', () => {
  it('shows no comparison by default', () => {
    renderPanel({});

    expect(screen.queryByTestId('stat-comparison-badge')).not.toBeInTheDocument();
  });

  it('shows the percent change in the short form without the basis', () => {
    renderPanel({ comparison: 'short' });

    expect(screen.getByTestId('stat-comparison-badge')).toHaveTextContent('200%');
    expect(screen.queryByText(/over /)).not.toBeInTheDocument();
  });

  it('shows the basis in the full form on a medium panel', () => {
    renderPanel({ comparison: 'full', size: 'medium' });

    expect(screen.getByText(/over /)).toBeInTheDocument();
  });

  it('shows the absolute change', () => {
    renderPanel({ comparison: 'short', comparisonValue: 'absolute' });

    expect(screen.getByTestId('stat-comparison-badge')).toHaveTextContent('+20');
  });

  it('shows both the absolute and percent change', () => {
    renderPanel({ comparison: 'short', comparisonValue: 'both' });

    expect(screen.getByTestId('stat-comparison-badge')).toHaveTextContent('+20 (200%)');
  });

  it('keeps showing the comparison for a v1 panel saved with showPercentChange', () => {
    renderPanel({ showPercentChange: true });

    expect(screen.getByTestId('stat-comparison-badge')).toBeInTheDocument();
  });

  it.each([
    { name: 'with a label', showLabel: true },
    { name: 'without a label', showLabel: false },
  ])('compares each value $name once per refresh and updates its badge', ({ showLabel }) => {
    const compare = jest.spyOn(comparisonInput, 'getComparisonInput');
    const getBadges = () => screen.getAllByTestId('stat-comparison-badge').map((badge) => badge.textContent);
    const options = { comparison: 'short', showLabel } as const;

    const { rerender } = renderPanel(options, [makeFrame([10, 20, 30]), makeFrame([40, 45, 50])]);
    expect(getBadges()).toEqual(['200%', '25%']);
    expect(compare).toHaveBeenCalledTimes(2);

    rerender(getPanel(options, [makeFrame([10, 20, 15]), makeFrame([40, 45, 10])]));
    expect(getBadges()).toEqual(['50%', '75%']);
    expect(compare).toHaveBeenCalledTimes(4);
  });
});
