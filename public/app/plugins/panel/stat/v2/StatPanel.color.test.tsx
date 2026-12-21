import { render } from '@testing-library/react';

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
    {
      name: 'value',
      type: FieldType.number,
      values: [10, 20, 30],
      config: { color: { mode: 'fixed', fixedColor: 'green' } },
    },
  ],
});

function renderPanel(options: Partial<StatV2Options>, series: DataFrame[] = [frame]) {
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
      fieldConfig: {
        defaults: { color: { mode: 'fixed', fixedColor: 'green' } },
        overrides: [],
      } as FieldConfigSource,
      replaceVariables: (v: string) => v,
    }
  );
  return render(<StatPanel {...props} />);
}

function getPanel(container: HTMLElement) {
  const panel = container.querySelector('[data-layout]');
  if (!(panel instanceof HTMLElement)) {
    throw new Error('panel not found');
  }
  return getComputedStyle(panel);
}

describe('StatPanel v2 color', () => {
  it('uses the default background for a new panel', () => {
    const { container } = renderPanel({});

    expect(getPanel(container).background).not.toContain('gradient');
    expect(getPanel(container).background).not.toBe('transparent');
  });

  it('fills with the mapped color and uses dark text', () => {
    const { container } = renderPanel({ colorStyle: 'solid' });

    expect(getPanel(container).background).toBe('rgb(115, 191, 105)');
    expect(getPanel(container).color).toBe('rgb(4, 6, 8)');
  });

  it('fills with the fixed color', () => {
    const { container } = renderPanel({ colorStyle: 'fixed', fixedColor: '#3274D9' });

    expect(getPanel(container).background).toBe('rgb(50, 116, 217)');
  });

  it('keeps showing the color of a v1 panel that was not migrated yet', () => {
    const { container } = renderPanel({ colorMode: 'background_solid' as never });

    expect(getPanel(container).background).toBe('rgb(115, 191, 105)');
  });
});
