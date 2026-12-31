import { render, screen, waitFor } from '@testing-library/react';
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
import { BigValueTextMode } from '@grafana/schema';

import { getPanelProps } from '../../test-utils';
import { defaultOptions } from '../panelcfg.gen';

import { StatPanel } from './StatPanel';
import { type StatV2Options } from './types';

function makeSeries(names: string[], linkCount = 0) {
  const links = ['Open server 1', 'Open server 2'].map((title, i) => ({ title, url: `/d/server-${i + 1}` }));
  return names.map((name) => {
    const config = { unit: 'percent', links: links.slice(0, linkCount) };
    const series = toDataFrame({ fields: [{ name, type: FieldType.number, values: [25, 50], config }] });
    series.fields[0].getLinks = getLinksSupplier(series, series.fields[0], {}, (v) => v);
    return series;
  });
}

function getPanel(options: Partial<StatV2Options>, series: ReturnType<typeof makeSeries>) {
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
      replaceVariables: (v: string) => v.replace('$blank', ''),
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

  it('keeps the name of a focused card open when the pointer leaves it', async () => {
    renderPanel({ showLabel: false }, makeSeries(['checkout-eu']));
    const card = screen.getByRole('group');

    await userEvent.tab();
    await userEvent.hover(card);
    await userEvent.unhover(card);
    expect(card).toHaveFocus();
    expect(screen.getByRole('tooltip')).toHaveTextContent('checkout-eu');

    await userEvent.tab();
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
  });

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

  it('leaves a cell without text to its own title', async () => {
    renderPanel({ showLabel: false, textMode: BigValueTextMode.None }, makeSeries(['checkout-eu']));

    await userEvent.hover(screen.getByRole('img', { name: 'checkout-eu\n50%' }));

    expect(screen.getByTitle('checkout-eu 50%')).toBeInTheDocument();
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
  });
});
