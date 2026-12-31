import { act, render, screen } from '@testing-library/react';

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

const makeFrame = (values = [10, 30], unit?: string) =>
  toDataFrame({ fields: [{ name: 'cpu', type: FieldType.number, values, config: { unit } }] });

function getPanel(options: Partial<StatV2Options>, series = [makeFrame()], width = 320, height = 400) {
  const props = getPanelProps<StatV2Options>(
    {
      ...defaultOptions,
      reduceOptions: { calcs: ['lastNotNull'], values: false },
      orientation: VizOrientation.Auto,
      text: {},
      showLabel: false,
      ...options,
    } as StatV2Options,
    {
      width,
      height,
      data: { state: LoadingState.Done, series, timeRange: getDefaultTimeRange() },
      fieldConfig: { defaults: {}, overrides: [] } as FieldConfigSource,
      replaceVariables: (v: string) => v,
    }
  );
  return <StatPanel {...props} />;
}

const renderPanel = (...args: Parameters<typeof getPanel>) => render(getPanel(...args));

const setCharacterWidth = (em: number) =>
  jest
    .spyOn(CanvasRenderingContext2D.prototype, 'measureText')
    .mockImplementation((text) => ({ width: text.replace(/[1-9]/g, '').length * em * 100 }) as TextMetrics);

afterEach(() => jest.restoreAllMocks());

describe('StatPanel v2 value fit', () => {
  it.each([
    { count: 4, options: {}, width: '186px', height: '294px' },
    { count: 45, options: {}, width: '93px', height: '49px' },
    { count: 45, options: { showLabel: true }, width: '186px', height: '144px' },
    { count: 45, options: { size: 'medium' }, width: '186px', height: '128px' },
    { count: 1000, options: {}, width: '53px', height: '24px' },
    { count: 1000, options: { showPercentChange: true }, width: '74px', height: '40px' },
  ] as const)(
    'lays out $count values with $options in $width by $height cells',
    ({ count, options, width, height }) => {
      setCharacterWidth(0.75);
      const { container } = renderPanel(options, Array(count).fill(makeFrame([25, 50], 'percent')), 745, 294);

      expect(container.querySelector('[data-layout]')).toHaveStyle({ width, height });
    }
  );

  it.each([
    { size: 'small', width: 68, height: 48, fontSize: '36px' },
    { size: 'small', width: 68, height: 48, fontSize: '', showLabel: true },
    { size: 'small', width: 90, height: 49, fontSize: '', unit: 'currencyUSD' },
    { size: 'small', width: 89, height: 49, fontSize: '37px', unit: 'currencyUSD' },
    { size: 'small', width: 62, height: 400, fontSize: '44px', badge: 'shown' },
    { size: 'small', width: 61, height: 400, fontSize: '44px', badge: 'left out' },
    { size: 'medium', width: 320, height: 99, fontSize: '', badge: 'shown' },
    { size: 'medium', width: 320, height: 98, fontSize: '56px', badge: 'shown' },
    { size: 'large', width: 320, height: 89, fontSize: '', badge: 'shown' },
    { size: 'large', width: 320, height: 88, fontSize: '49px', badge: 'shown' },
  ] as const)(
    'fits a $size value into $width by $height',
    ({ size, width, height, fontSize, badge, unit, showLabel = false }) => {
      setCharacterWidth(0.5);
      renderPanel({ showLabel, size, showPercentChange: Boolean(badge) }, [makeFrame([10, 30], unit)], width, height);

      expect(screen.getByText(/^\$?30$/).parentElement!.style.fontSize).toBe(fontSize);
      expect(screen.queryAllByTestId('stat-comparison-badge')).toHaveLength(badge === 'shown' ? 1 : 0);
    }
  );

  it('fits the value and its badge again when the data refreshes', () => {
    setCharacterWidth(0.5);
    const { rerender } = renderPanel({ comparison: 'short' }, [makeFrame([10, 30])], 62);
    expect(screen.getByText('30').parentElement).toHaveStyle({ fontSize: '44px' });
    expect(screen.getByTestId('stat-comparison-badge')).toHaveTextContent('200%');

    rerender(getPanel({ comparison: 'short' }, [makeFrame([10, 310])], 62));

    expect(screen.getByText('310').parentElement).toHaveStyle({ fontSize: '30px' });
    expect(screen.queryByTestId('stat-comparison-badge')).not.toBeInTheDocument();
  });

  it('fits the value again once web fonts have loaded', async () => {
    let finishLoading = () => {};
    const ready = new Promise<void>((resolve) => (finishLoading = resolve));
    Object.assign(document.fonts, { status: 'loading', ready });
    setCharacterWidth(0.5);
    renderPanel({}, [makeFrame([25, 50], 'percent')], 70);
    expect(screen.getByText('50').parentElement).toHaveStyle({ fontSize: '40px' });

    setCharacterWidth(0.6);
    Object.assign(document.fonts, { status: 'loaded' });
    await act(async () => finishLoading());

    expect(screen.getByText('50').parentElement).toHaveStyle({ fontSize: '33px' });
    expect(screen.getByText('%')).toHaveStyle({ fontSize: '15px' });
  });
});
