import { type FieldDisplay } from '@grafana/data';

import { getNameAlignmentFactors, getNameBox, getNameFontSize } from './nameLayout';

jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  measureText: (text: string, fontSize: number) => ({
    width: [...text].reduce((sum, char) => sum + (char === char.toUpperCase() ? 0.75 : 0.5) * fontSize, 0),
  }),
}));

function makeValue(title: string | undefined): FieldDisplay {
  return { name: '', field: {}, display: { text: '1', numeric: 1, title }, hasLinks: false };
}

describe('getNameAlignmentFactors', () => {
  it('picks the widest name, which can have fewer characters than the longest one', () => {
    expect(getNameAlignmentFactors([makeValue('payments'), makeValue('GATEWAY')]).title).toBe('GATEWAY');
  });

  it('has an empty title when there is no data', () => {
    expect(getNameAlignmentFactors([makeValue(undefined)]).title).toBe('');
  });
});

describe('getNameBox', () => {
  it.each([
    { size: 'medium', hasComparison: false, height: 32 },
    { size: 'medium', hasComparison: true, height: 54 },
    { size: 'large', hasComparison: true, height: 56 },
  ] as const)('is as tall as the largest $size name beside a chart, comparison: $hasComparison', (cell) => {
    expect(getNameBox('payments', cell.size, 150, cell.hasComparison)).toEqual({ width: 75, height: cell.height });
  });

  it.each([
    { cell: 40, width: 40 },
    { cell: 60, width: 58 },
    { cell: 150, width: 75 },
    { cell: 400, width: 98 },
  ])('takes $width of $cell pixels, half of them unless the name needs more or less', ({ cell, width }) => {
    expect(getNameBox('payments', 'large', cell, false).width).toBe(width);
  });
});

describe('getNameFontSize', () => {
  const plain = { hasChart: false, hasComparison: false };

  it.each([
    { size: 'small', fontSize: 'clamp(12px, 24.5cqi, 44px)' },
    { size: 'medium', fontSize: 'clamp(12px, 24.5cqi, 56px)' },
    { size: 'large', fontSize: 'clamp(14px, 24.5cqi, 56px)' },
  ] as const)('fills the width with the name, from the label to the stat size of $size', ({ size, fontSize }) => {
    expect(getNameFontSize('payments', { ...plain, size, height: 200 })).toBe(fontSize);
  });

  it('stays within the height of a short cell', () => {
    expect(getNameFontSize('payments', { ...plain, size: 'small', height: 40 })).toBe('clamp(12px, 24.5cqi, 18px)');
  });

  it.each([
    { size: 'small', fontSize: 'clamp(12px, 24.5cqi, 36px)' },
    { size: 'medium', fontSize: 'clamp(12px, 24.5cqi, 19.5px)' },
    { size: 'large', fontSize: 'clamp(14px, 24.5cqi, 18px)' },
  ] as const)('leaves a line for the comparison unless it is beside the name: $size', ({ size, fontSize }) => {
    expect(getNameFontSize('payments', { ...plain, size, height: 64, hasComparison: true })).toBe(fontSize);
  });

  it.each([
    { size: 'small', fontSize: 'clamp(12px, 24.5cqi, 20px)' },
    { size: 'medium', fontSize: 'clamp(12px, 24.5cqi, 24px)' },
    { size: 'large', fontSize: 'clamp(14px, 24.5cqi, 24px)' },
  ] as const)('stops at the unit size beside a chart: $size', ({ size, fontSize }) => {
    expect(getNameFontSize('payments', { ...plain, size, height: 200, hasChart: true })).toBe(fontSize);
  });
});
