import { render } from '@testing-library/react';

import { type DisplayValue } from '@grafana/data';

import { StatLayout, type ChartBox, type StatLayoutProps } from './StatLayout';

let calls = 0;
const defaultSizes = [
  { width: 120, height: 100 },
  { width: 120, height: 70 },
];
let sizes = defaultSizes;
jest.mock('react-use/lib/useMeasure', () => ({
  __esModule: true,
  default: () => [jest.fn(), sizes[calls++ % 2]],
}));

jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  measureText: (text: string, fontSize: number) => ({ width: text.length * 0.5 * fontSize }),
}));

beforeEach(() => {
  calls = 0;
  sizes = defaultSizes;
});

const value: DisplayValue = { text: '80.0', numeric: 80, title: 'Requests' };

function chartBoxFor(height: number, size: 'small' | 'medium' = 'medium') {
  let box: ChartBox | undefined;
  render(
    <StatLayout
      value={value}
      size={size}
      format="wide"
      width={256}
      height={height}
      renderChart={(b) => {
        box = b;
        return <span />;
      }}
    />
  );
  return box;
}

describe('StatLayout backdrop chart', () => {
  it('stops below the stat, with a gap, when half the panel would run behind it', () => {
    expect(chartBoxFor(128)?.height).toBe(34);
  });

  it('stops below the stat on small too, with a tighter gap', () => {
    expect(chartBoxFor(100, 'small')).toBeUndefined();
    expect(chartBoxFor(140, 'small')?.height).toBe(54);
  });

  it('keeps half the panel height when the stat is clear of it', () => {
    expect(chartBoxFor(300)?.height).toBe(150);
  });
});

describe('StatLayout name in a cell too small for its chart', () => {
  const name = 'Backend-ops-01';

  function setup(props: Pick<StatLayoutProps, 'size' | 'format' | 'width' | 'height'>) {
    const renderChart = jest.fn(() => <span />);
    const { container } = render(
      <StatLayout value={{ ...value, title: name }} widestName={name} renderChart={renderChart} {...props} />
    );
    return { renderChart, text: container.firstElementChild!.firstElementChild! };
  }

  it('fills the cell', () => {
    sizes = [
      { width: 100, height: 20 },
      { width: 100, height: 20 },
    ];
    const { renderChart, text } = setup({ size: 'large', format: 'wide', width: 160, height: 200 });

    expect(renderChart).not.toHaveBeenCalled();
    expect(getComputedStyle(text).flexGrow).toBe('1');
  });

  it('gives up the width it filled once the chart fits beside it', () => {
    sizes = [
      { width: 368, height: 32 },
      { width: 368, height: 32 },
    ];
    const { text } = setup({ size: 'large', format: 'wide', width: 400, height: 200 });

    expect(getComputedStyle(text).flexGrow).not.toBe('1');
    expect(getComputedStyle(text).minWidth).toBe('172px');
  });

  it.each([
    { size: 'medium', box: { placement: 'below-bleed', width: 368, height: 144 } },
    { size: 'large', box: { placement: 'below', width: 368, height: 128 } },
  ] as const)('gives up the height it filled once the chart fits below it on $size', ({ size, box }) => {
    sizes = [
      { width: 368, height: 168 },
      { width: 368, height: 32 },
    ];
    const { renderChart } = setup({ size, format: 'tall', width: 400, height: 200 });

    expect(renderChart).toHaveBeenCalledWith(box);
  });

  it('leaves the height to a chart that still fits below a long, small name', () => {
    sizes = [
      { width: 368, height: 19 },
      { width: 368, height: 19 },
    ];
    const { renderChart, text } = setup({ size: 'large', format: 'tall', width: 400, height: 90 });

    expect(renderChart).toHaveBeenCalledWith({ placement: 'below', width: 368, height: 31 });
    expect(getComputedStyle(text).flexGrow).not.toBe('1');
  });
});
