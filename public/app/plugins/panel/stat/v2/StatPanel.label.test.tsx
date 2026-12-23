import { act, render, screen } from '@testing-library/react';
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
    const series = toDataFrame({ fields: [{ name, type: FieldType.number, values: [50], config }] });
    series.fields[0].getLinks = getLinksSupplier(series, series.fields[0], {}, (v) => v);
    return series;
  });
}

function renderPanel(options: Partial<StatV2Options>, series = [frame], width = 320, height = 400) {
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
      replaceVariables: (v: string) => v.replace('$env', 'prod'),
    }
  );
  return render(<StatPanel {...props} />);
}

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
    { linkCount: 1, role: 'link' },
    { linkCount: 2, role: 'button' },
  ])('tells equal values with $linkCount links apart by pointer and keyboard', async ({ linkCount, role }) => {
    renderPanel({ showLabel: false }, makeSeries(['checkout-eu', 'checkout-us'], linkCount));
    const [eu, us] = screen.getAllByRole(role);

    await userEvent.hover(us);
    expect(screen.getByRole('tooltip')).toHaveTextContent('checkout-us');
    await userEvent.unhover(us);
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();

    await userEvent.tab();
    expect(eu).toHaveFocus();
    expect(screen.getByRole('tooltip')).toHaveTextContent('checkout-eu');
    await userEvent.keyboard('{Escape}');
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
  });

  it('swaps the name for the link menu when a card with several links is clicked', async () => {
    renderPanel({ showLabel: false }, makeSeries(['checkout-eu'], 2));

    await userEvent.click(screen.getByRole('button', { name: 'checkout-eu 50 %' }));

    expect(screen.getByRole('menuitem', { name: 'Open server 2' })).toHaveAttribute('href', '/d/server-2');
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
  });

  it('shows the full name of a truncated label', async () => {
    jest.spyOn(Element.prototype, 'scrollWidth', 'get').mockReturnValue(200);
    renderPanel({}, makeSeries(['checkout-eu']));

    await userEvent.hover(await screen.findByRole('group', { name: 'checkout-eu 50%' }));

    expect(screen.getByRole('tooltip')).toHaveTextContent('checkout-eu');
  });

  it('adds neither a tooltip nor a tab stop to a readable label', async () => {
    renderPanel({}, makeSeries(['checkout-eu']));

    await userEvent.hover(screen.getByText('checkout-eu'));
    await userEvent.tab();

    expect(document.body).toHaveFocus();
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
  });
});

describe('StatPanel v2 value fit', () => {
  const setCharacterWidth = (em: number) =>
    jest
      .spyOn(CanvasRenderingContext2D.prototype, 'measureText')
      .mockImplementation((text) => ({ width: text.length * em * 100 }) as TextMetrics);

  it.each([
    { showLabel: false, cell: { width: '93px', height: '49px' } },
    { showLabel: true, cell: { width: '186px', height: '144px' } },
  ])('lays out 45 values as $cell.width by $cell.height cells with showLabel $showLabel', ({ showLabel, cell }) => {
    setCharacterWidth(0.75);
    const { container } = renderPanel({ showLabel }, makeSeries(Array(45).fill('cpu')), 745, 294);

    expect(container.querySelector('[data-layout]')).toHaveStyle(cell);
  });

  it('fits the value again once web fonts have loaded', () => {
    const fonts = new EventTarget();
    Object.assign(document.fonts, { addEventListener: fonts.addEventListener.bind(fonts) });
    setCharacterWidth(0.5);
    renderPanel({ showLabel: false }, makeSeries(['checkout-eu']), 70);
    expect(screen.getByText('50').parentElement).toHaveStyle({ fontSize: '40px' });

    setCharacterWidth(0.6);
    act(() => fonts.dispatchEvent(new Event('loadingdone')));

    expect(screen.getByText('50').parentElement).toHaveStyle({ fontSize: '33px' });
    expect(screen.getByText('%')).toHaveStyle({ fontSize: '15px' });
  });
});
