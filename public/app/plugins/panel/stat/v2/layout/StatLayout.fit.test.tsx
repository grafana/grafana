import { render, screen } from '@testing-library/react';

import { type DisplayValue } from '@grafana/data';

import { StatLayout, type StatLayoutProps } from './StatLayout';

// A fixed-width font, so the fitted sizes do not depend on the canvas in jsdom.
jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  measureText: (text: string, fontSize: number) => ({ width: text.length * fontSize * 0.6 }),
}));

const value: DisplayValue = { text: '100', numeric: 100, title: 'value' };

function setup(overrides?: Partial<StatLayoutProps>) {
  return render(<StatLayout value={value} size="small" format="wide" width={340} height={300} {...overrides} />);
}

function statFontSize() {
  return parseFloat(getComputedStyle(screen.getByText('100').parentElement!).fontSize);
}

describe('StatLayout fit', () => {
  it('keeps the size type spec without fit', () => {
    setup();

    expect(statFontSize()).toBe(44);
  });

  it('grows a single stat to use a spacious panel', () => {
    setup({ fit: true, width: 200 });

    // 200px less 12px padding on each side; '100' is 79.2px wide at 44px.
    expect(statFontSize()).toBe(Math.floor(44 * (176 / 79.2)));
  });

  it('stops growing at three times the size type spec', () => {
    setup({ fit: true, width: 2000, height: 2000 });

    expect(statFontSize()).toBe(132);
  });

  it('never shrinks the stat below the size type spec', () => {
    setup({ fit: true, width: 120, height: 60 });

    expect(statFontSize()).toBe(44);
  });

  it('grows the label and badge with the stat, but less', () => {
    const comparison = jest.fn((badgeHeight: number) => <span>badge</span>);
    setup({ fit: true, comparison });

    expect(comparison).toHaveBeenCalledWith(Math.floor(16 * 1.5));
    expect(getComputedStyle(screen.getByText('value')).fontSize).toBe(`${Math.floor(12 * 1.5)}px`);
  });

  it('keeps the badge at its size when a long label leaves it no room to grow', () => {
    const comparison = jest.fn((badgeHeight: number) => <span>badge</span>);
    setup({
      fit: true,
      value: { ...value, title: 'A label that already fills the panel width' },
      comparison,
      comparisonText: { badge: '+100' },
    });

    expect(comparison).toHaveBeenCalledWith(16);
  });

  it('passes the size badge height when the panel has no room to spare', () => {
    const comparison = jest.fn((badgeHeight: number) => <span>badge</span>);
    setup({ fit: true, width: 120, height: 60, comparison });

    expect(comparison).toHaveBeenCalledWith(16);
  });
});
