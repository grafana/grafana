import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import {
  type FieldConfigSource,
  FieldType,
  LoadingState,
  getDefaultTimeRange,
  getLinksSupplier,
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

function makeSeries(names: string[], linkCount = 0) {
  const links = ['Open server 1', 'Open server 2'].map((title, i) => ({ title, url: `/d/server-${i + 1}` }));
  return names.map((name) => {
    const config = { unit: 'percent', links: links.slice(0, linkCount) };
    const series = toDataFrame({ fields: [{ name, type: FieldType.number, values: [25, 50], config }] });
    series.fields[0].getLinks = getLinksSupplier(series, series.fields[0], {}, (v) => v);
    return series;
  });
}

function getPanel(options: Partial<StatV2Options>, series = [frame], width = 320, height = 400) {
  const props = getPanelProps<StatV2Options>(
    {
      ...defaultOptions,
      reduceOptions: { calcs: ['lastNotNull'], values: false },
      orientation: VizOrientation.Auto,
      text: {},
      ...options,
    } as StatV2Options,
    {
      width,
      height,
      data: { state: LoadingState.Done, series, timeRange: getDefaultTimeRange() },
      fieldConfig: { defaults: {}, overrides: [] } as FieldConfigSource,
      replaceVariables: (v: string) => v.replace('$env', 'prod').replace('$blank', ''),
    }
  );
  return <StatPanel {...props} />;
}

const renderPanel = (...args: Parameters<typeof getPanel>) => render(getPanel(...args));

const { matches } = Element.prototype;
Element.prototype.matches = function (this: Element, selector: string) {
  return matches.call(this, selector.replace(':focus-visible', ':focus'));
} as typeof matches;

afterEach(() => jest.restoreAllMocks());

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

describe('StatPanel v2 series names', () => {
  it.each([
    { linkCount: 0, role: 'group' },
    { linkCount: 0, role: 'group', labelText: '$blank' },
    { linkCount: 1, role: 'link' },
    { linkCount: 2, role: 'button' },
  ])(
    'tells equal values with $linkCount links apart by pointer and keyboard',
    async ({ linkCount, role, labelText }) => {
      renderPanel({ showLabel: Boolean(labelText), labelText }, makeSeries(['checkout-eu', 'checkout-us'], linkCount));
      const [eu, us] = screen.getAllByRole(role);

      await userEvent.hover(us);
      expect(screen.getByRole('tooltip')).toHaveTextContent('checkout-us');
      await userEvent.unhover(us);
      expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();

      await userEvent.tab();
      expect(eu).toHaveFocus();
      expect(screen.getByRole('tooltip')).toHaveTextContent('checkout-eu');
      await userEvent.tab();
      expect(screen.getByRole('tooltip')).toHaveTextContent('checkout-us');
      await userEvent.keyboard('{Escape}');
      expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
    }
  );

  it('swaps the name for the link menu when a card with several links is clicked', async () => {
    renderPanel({ showLabel: false }, makeSeries(['checkout-eu'], 2));

    await userEvent.click(screen.getByRole('button', { name: 'checkout-eu 50 %' }));

    expect(screen.getByRole('menuitem', { name: 'Open server 2' })).toHaveAttribute('href', '/d/server-2');
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
  });

  it('names a card only while its label is cut off', async () => {
    const textRect = jest.spyOn(Range.prototype, 'getBoundingClientRect').mockReturnValue({ width: 0 } as DOMRect);
    const { rerender } = renderPanel({}, makeSeries(['eu']));
    await userEvent.hover(screen.getByText('eu'));
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();

    textRect.mockReturnValue({ width: 0.1 } as DOMRect);
    rerender(getPanel({}, makeSeries(['checkout-eu'])));
    expect(await screen.findByRole('tooltip')).toHaveTextContent('checkout-eu');
    const card = screen.getByRole('group', { name: 'checkout-eu 50%' });
    expect(card).toHaveAttribute('tabindex', '0');

    textRect.mockReturnValue({ width: 0 } as DOMRect);
    rerender(getPanel({}, makeSeries(['eu'])));
    await waitFor(() => expect(screen.queryByRole('tooltip')).not.toBeInTheDocument());
    expect(card).toHaveAttribute('tabindex', '-1');
  });
});

describe('StatPanel v2 value fit', () => {
  const setCharacterWidth = (em: number) =>
    jest
      .spyOn(CanvasRenderingContext2D.prototype, 'measureText')
      .mockImplementation((text) => ({ width: text.replace(/[1-9]/g, '').length * em * 100 }) as TextMetrics);

  it.each([
    { count: 4, options: {}, width: '186px', height: '294px' },
    { count: 45, options: {}, width: '93px', height: '49px' },
    { count: 45, options: { showLabel: true }, width: '186px', height: '144px' },
    { count: 1000, options: {}, width: '53px', height: '24px' },
    { count: 1000, options: { showPercentChange: true }, width: '74px', height: '40px' },
  ])('lays out $count values with $options in $width by $height cells', ({ count, options, width, height }) => {
    setCharacterWidth(0.75);
    const { container } = renderPanel({ showLabel: false, ...options }, makeSeries(Array(count).fill('cpu')), 745, 294);

    expect(container.querySelector('[data-layout]')).toHaveStyle({ width, height });
  });

  it.each([
    { size: 'small', width: 68, height: 49, fontSize: '' },
    { size: 'small', width: 68, height: 48, fontSize: '36px' },
    { size: 'small', width: 68, height: 48, fontSize: '', showLabel: true },
    { size: 'small', width: 67, height: 49, fontSize: '37px' },
    { size: 'small', width: 20, height: 20, fontSize: '14px' },
    { size: 'small', width: 320, height: 77, fontSize: '', badge: 'shown' },
    { size: 'small', width: 320, height: 76, fontSize: '44px', badge: 'shown' },
    { size: 'small', width: 320, height: 39, fontSize: '28px', badge: 'left out' },
    { size: 'small', width: 62, height: 400, fontSize: '44px', badge: 'shown' },
    { size: 'small', width: 61, height: 400, fontSize: '44px', badge: 'left out' },
    { size: 'medium', width: 320, height: 99, fontSize: '', badge: 'shown' },
    { size: 'medium', width: 320, height: 98, fontSize: '56px', badge: 'shown' },
    { size: 'large', width: 320, height: 89, fontSize: '', badge: 'shown' },
    { size: 'large', width: 320, height: 88, fontSize: '49px', badge: 'shown' },
  ] as const)(
    'fits a $size value into $width by $height',
    ({ size, width, height, fontSize, badge, showLabel = false }) => {
      setCharacterWidth(0.5);
      renderPanel({ showLabel, size, showPercentChange: Boolean(badge) }, [frame], width, height);

      expect(screen.getByText('30').parentElement!.style.fontSize).toBe(fontSize);
      expect(screen.queryAllByTestId('stat-comparison-badge')).toHaveLength(badge === 'shown' ? 1 : 0);
    }
  );

  it('fits the value again once web fonts have loaded', async () => {
    let finishLoading = () => {};
    const ready = new Promise<void>((resolve) => (finishLoading = resolve));
    Object.assign(document.fonts, { status: 'loading', ready });
    setCharacterWidth(0.5);
    renderPanel({ showLabel: false }, makeSeries(['checkout-eu']), 70);
    expect(screen.getByText('50').parentElement).toHaveStyle({ fontSize: '40px' });

    setCharacterWidth(0.6);
    Object.assign(document.fonts, { status: 'loaded' });
    await act(async () => finishLoading());

    expect(screen.getByText('50').parentElement).toHaveStyle({ fontSize: '33px' });
    expect(screen.getByText('%')).toHaveStyle({ fontSize: '15px' });
  });
});
