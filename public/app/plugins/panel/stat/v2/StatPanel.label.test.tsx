import { render, screen } from '@testing-library/react';

import {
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

const frame = toDataFrame({
  fields: [
    { name: 'time', type: FieldType.time, values: [1, 2, 3] },
    { name: 'cpu', type: FieldType.number, values: [10, 20, 30] },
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
      replaceVariables: (v: string) => v.replace('$env', 'prod'),
    }
  );
  return render(<StatPanel {...props} />);
}

describe('StatPanel v2 label', () => {
  it('shows the name from the data', () => {
    renderPanel({});

    expect(screen.getByText('cpu')).toBeInTheDocument();
  });

  it('shows custom text with variables replaced', () => {
    renderPanel({ labelText: 'CPU in $env' });

    expect(screen.getByText('CPU in prod')).toBeInTheDocument();
    expect(screen.queryByText('cpu')).not.toBeInTheDocument();
  });

  it('hides the label but keeps the value', () => {
    renderPanel({ showLabel: false });

    expect(screen.queryByText('cpu')).not.toBeInTheDocument();
    expect(screen.getByText('30')).toBeInTheDocument();
  });
});
