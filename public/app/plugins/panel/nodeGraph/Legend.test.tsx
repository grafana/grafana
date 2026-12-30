import { render, screen } from '@testing-library/react';

import { FieldColorModeId } from '@grafana/data';

import { Legend } from './Legend';
import { type NodeDatum } from './types';

describe('Legend', () => {
  it('renders ok without nodes', () => {
    render(<Legend nodes={[]} onSort={(sort) => {}} sortable={false} />);
  });

  it('renders ok with color fields', () => {
    const nodes = [
      {
        id: 'nodeId',
        mainStat: { config: { displayName: 'stat1' } },
        secondaryStat: { config: { displayName: 'stat2' } },
        arcSections: [{ config: { displayName: 'error', color: { mode: FieldColorModeId.Fixed, fixedColor: 'red' } } }],
      },
    ] as NodeDatum[];
    render(<Legend nodes={nodes} onSort={(sort) => {}} sortable={false} />);
    const items = screen.getAllByTestId(/VizLegend series/);
    expect(items.length).toBe(3);

    const item = screen.getByTestId(/VizLegend series error/);
    expect((item.firstChild as HTMLDivElement).style.getPropertyValue('background')).toBe('rgb(242, 73, 92)');
  });

  it('names sort buttons by field name without a pressed state', () => {
    const nodes = [
      {
        id: 'nodeId',
        mainStat: { config: { displayName: 'stat1' } },
        arcSections: [],
      },
    ] as unknown as NodeDatum[];
    render(<Legend nodes={nodes} onSort={(sort) => {}} sortable={true} />);
    const button = screen.getByRole('button', { name: 'stat1' });
    expect(button).not.toHaveAttribute('aria-pressed');
  });
});
