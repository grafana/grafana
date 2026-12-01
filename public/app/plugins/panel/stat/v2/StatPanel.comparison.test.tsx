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
import { type StatV2Options } from './types';

const frame: DataFrame = toDataFrame({
  fields: [
    { name: 'time', type: FieldType.time, values: [1, 2, 3], config: {} },
    { name: 'value', type: FieldType.number, values: [10, 20, 30], config: {} },
  ],
});

function renderPanel(options: Partial<StatV2Options>) {
  const props = getPanelProps<StatV2Options>(
    {
      ...defaultOptions,
      reduceOptions: { calcs: ['lastNotNull'], values: false },
      orientation: VizOrientation.Auto,
      text: {},
      ...options,
    } as StatV2Options,
    {
      data: { state: LoadingState.Done, series: [frame], timeRange: getDefaultTimeRange() },
      fieldConfig: { defaults: {}, overrides: [] } as FieldConfigSource,
      replaceVariables: (v: string) => v,
    }
  );
  return render(<StatPanel {...props} />);
}

describe('StatPanel v2 comparison', () => {
  it('shows no comparison by default', () => {
    renderPanel({});

    expect(screen.queryByTestId('stat-comparison-badge')).not.toBeInTheDocument();
  });

  it('shows the percent change in the short form without the basis', () => {
    renderPanel({ comparison: 'short' });

    expect(screen.getByTestId('stat-comparison-badge')).toHaveTextContent('200%');
    expect(screen.queryByText(/vs previous/)).not.toBeInTheDocument();
  });

  it('shows the basis in the full form on a medium panel', () => {
    renderPanel({ comparison: 'full', size: 'medium' });

    expect(screen.getByText(/vs previous/)).toBeInTheDocument();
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
});
