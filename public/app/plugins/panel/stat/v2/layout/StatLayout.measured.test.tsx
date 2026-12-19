import { render } from '@testing-library/react';

import { type DisplayValue } from '@grafana/data';

import { StatLayout, type ChartBox } from './StatLayout';

let calls = 0;
const sizes = [
  { width: 120, height: 100 },
  { width: 120, height: 70 },
];
jest.mock('react-use/lib/useMeasure', () => ({
  __esModule: true,
  default: () => [jest.fn(), sizes[calls++ % 2]],
}));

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
  beforeEach(() => {
    calls = 0;
  });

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
