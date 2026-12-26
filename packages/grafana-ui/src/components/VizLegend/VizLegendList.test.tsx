import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { type LegendPlacement } from '@grafana/schema';

import { VizLegendList } from './VizLegendList';
import { type VizLegendItem } from './types';

function makeItem(label: string, yAxis = 1): VizLegendItem {
  return { label, color: 'red', yAxis };
}

const filterAction = <span data-testid="filter">Filter</span>;

describe('VizLegendList', () => {
  it('renders all items for bottom placement, splitting by yAxis', () => {
    render(<VizLegendList placement="bottom" items={[makeItem('Left', 1), makeItem('Right', 2)]} />);
    expect(screen.getByText('Left')).toBeInTheDocument();
    expect(screen.getByText('Right')).toBeInTheDocument();
  });

  it('renders filterAction in left section (or right section if no left items)', () => {
    const { unmount } = render(
      <VizLegendList placement="bottom" items={[makeItem('A', 1)]} filterAction={filterAction} />
    );
    expect(screen.getByTestId('filter')).toBeInTheDocument();
    unmount();

    render(<VizLegendList placement="bottom" items={[makeItem('R', 2)]} filterAction={filterAction} />);
    expect(screen.getByTestId('filter')).toBeInTheDocument();
  });

  it.each([
    { desc: 'both axes', items: [makeItem('A', 1), makeItem('B', 2)], lists: ['A', 'B'] },
    { desc: 'the left axis', items: [makeItem('A', 1)], lists: ['A'] },
    { desc: 'the right axis', items: [makeItem('B', 2)], lists: ['B'] },
  ])('renders one list per axis and a single filterAction for bottom items on $desc', ({ items, lists }) => {
    render(<VizLegendList placement="bottom" items={items} filterAction={filterAction} />);
    expect(screen.getAllByRole('list').map((list) => list.textContent)).toEqual(lists);
    expect(screen.getAllByTestId('filter')).toHaveLength(1);
  });

  it.each<{ from: LegendPlacement; to: LegendPlacement }>([
    { from: 'bottom', to: 'right' },
    { from: 'right', to: 'bottom' },
  ])(
    'keeps the right axis items of a $from legend expanded when the left axis items go away and it moves to the $to',
    async ({ from, to }) => {
      const rightAxisItems = [makeItem('B', 2), makeItem('C', 2)];
      const { rerender } = render(
        <VizLegendList placement={from} items={[makeItem('A', 1), ...rightAxisItems]} limit={1} />
      );
      await userEvent.click(screen.getByRole('button', { name: /show all/ }));

      rerender(<VizLegendList placement={from} items={rightAxisItems} limit={1} />);
      expect(screen.getAllByRole('list').map((list) => list.textContent)).toEqual(['BC']);

      rerender(<VizLegendList placement={to} items={rightAxisItems} limit={1} />);
      expect(screen.getAllByRole('list').map((list) => list.textContent)).toEqual(['BC']);
    }
  );

  it('renders all items in a single column for right placement with filterAction', () => {
    render(
      <VizLegendList placement="right" items={[makeItem('A', 1), makeItem('B', 2)]} filterAction={filterAction} />
    );
    expect(screen.getByText('A')).toBeInTheDocument();
    expect(screen.getByText('B')).toBeInTheDocument();
    expect(screen.getByTestId('filter')).toBeInTheDocument();
  });

  it('uses custom itemRenderer when provided', () => {
    const itemRenderer = jest.fn((item: VizLegendItem) => <span>{item.label}-custom</span>);
    render(<VizLegendList placement="bottom" items={[makeItem('A')]} itemRenderer={itemRenderer} />);
    expect(screen.getByText('A-custom')).toBeInTheDocument();
    expect(itemRenderer).toHaveBeenCalled();
  });
});
