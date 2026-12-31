import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import {
  type FieldConfigSource,
  FieldType,
  getDefaultTimeRange,
  LoadingState,
  toDataFrame,
  VizOrientation,
} from '@grafana/data';
import { BigValueGraphMode, BigValueTextMode } from '@grafana/schema';

import { getPanelProps } from '../../test-utils';
import { defaultOptions } from '../panelcfg.gen';

import { StatPanel } from './StatPanel';
import { type StatV2Options } from './types';

function makeFrame(name: string, fixedColor = '#00ff00', links: string[] = []) {
  const frame = toDataFrame({
    fields: [
      { name: 'time', type: FieldType.time, values: [1, 2, 3] },
      {
        name,
        type: FieldType.number,
        values: [10, 20, 30],
        config: { color: { mode: 'fixed', fixedColor }, links: links.map((title) => ({ title, url: `/${title}` })) },
      },
    ],
  });
  const [, origin] = frame.fields;
  origin.getLinks = () => links.map((title) => ({ title, href: `/${title}`, target: undefined, origin }));
  return frame;
}

const makeFrames = (count: number) => Array.from({ length: count }, (_, i) => makeFrame(`s${i}`));

function renderPanel(options: Partial<StatV2Options> = {}, series = [makeFrame('cpu')], width = 600, height = 200) {
  const props = getPanelProps<StatV2Options>(
    {
      ...defaultOptions,
      reduceOptions: { calcs: ['lastNotNull'], values: false },
      orientation: VizOrientation.Auto,
      graphMode: BigValueGraphMode.None,
      textMode: BigValueTextMode.None,
      showLabel: false,
      size: 'small',
      colorStyle: 'solid',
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
  return render(<StatPanel {...props} />);
}

function getBoxes() {
  return screen.getAllByRole('img').map((cell) => {
    const { left, top, width, height } = cell.parentElement!.style;
    return { left: parseFloat(left), top: parseFloat(top), width: parseFloat(width), height: parseFloat(height) };
  });
}

describe('StatPanel v2 saved without text', () => {
  it('fits every series in the panel, with only its color showing', () => {
    const { container } = renderPanel({}, makeFrames(200), 996, 142);
    const boxes = getBoxes();

    expect(boxes).toHaveLength(200);
    expect(Math.max(...boxes.map((b) => b.left + b.width))).toBeCloseTo(996);
    expect(Math.max(...boxes.map((b) => b.top + b.height))).toBeCloseTo(142);
    expect(container).toHaveTextContent('');
  });

  it('fills each cell with the color of its value and names it on hover', () => {
    renderPanel({}, [makeFrame('cpu', '#00ff00'), makeFrame('mem', '#ff0000')]);

    expect(screen.getByTitle('cpu 30')).toHaveStyle({ background: '#00ff00' });
    expect(screen.getByTitle('mem 30')).toHaveStyle({ background: '#ff0000' });
  });

  it.each([
    { saved: VizOrientation.Horizontal, count: 8, width: 600, height: 22 },
    { saved: VizOrientation.Vertical, count: 8, width: 72, height: 200 },
    { saved: undefined, count: 8, width: 148, height: 99 },
    { saved: VizOrientation.Horizontal, count: 60, width: 37, height: 48 },
  ])('gives $count series saved as $saved cells of $width x $height', ({ saved, count, width, height }) => {
    renderPanel({ orientation: saved }, makeFrames(count));
    const [first] = getBoxes();

    expect([Math.round(first.width), Math.round(first.height)]).toEqual([width, height]);
  });

  it('keeps the No data text', () => {
    renderPanel({}, []);

    expect(screen.getByText('No data')).toBeInTheDocument();
    expect(screen.queryByRole('img')).not.toBeInTheDocument();
  });

  it('draws the chart of every series', () => {
    renderPanel({ graphMode: BigValueGraphMode.Area }, makeFrames(2));

    expect(screen.getAllByTestId('stat-chart')).toHaveLength(2);
  });

  it('shows the change without its basis, whatever the saved size', () => {
    renderPanel({ comparison: 'full', size: 'medium' });

    expect(screen.getByTestId('stat-comparison-badge')).toHaveTextContent('200%');
    expect(screen.queryByText(/over /)).not.toBeInTheDocument();
  });

  it('keeps the change in the name of a cell that has no room for it', () => {
    renderPanel({ comparison: 'short' }, makeFrames(1000));

    expect(screen.queryByTestId('stat-comparison-badge')).not.toBeInTheDocument();
    expect(screen.getAllByRole('img')[0]).toHaveAccessibleName(expect.stringContaining('s0\n30\nUp 20 (200%)'));
  });

  it('keeps a single data link', () => {
    renderPanel({}, [makeFrame('cpu', 'green', ['host'])]);

    expect(screen.getByRole('link')).toHaveAttribute('href', '/host');
    expect(screen.getByRole('link')).toContainElement(screen.getByRole('img', { name: 'cpu\n30' }));
  });

  it('opens the menu of several data links', async () => {
    renderPanel({}, [makeFrame('cpu', 'green', ['host', 'logs'])]);

    await userEvent.click(screen.getByRole('button', { name: 'cpu\n30' }));

    expect(screen.getByRole('menuitem', { name: 'host' })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: 'logs' })).toBeInTheDocument();
  });
});
