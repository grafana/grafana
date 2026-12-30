import { type FieldDisplay } from '@grafana/data';

import { getNameAlignmentFactors, getNameFit } from './nameLayout';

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

describe('getNameFit', () => {
  const plain = { hasChart: false, hasComparison: false };

  it.each([
    { size: 'small', fontSize: 'clamp(12px, 24.5cqi, 44px)' },
    { size: 'medium', fontSize: 'clamp(12px, 24.5cqi, 56px)' },
    { size: 'large', fontSize: 'clamp(14px, 24.5cqi, 56px)' },
  ] as const)('fills the width with the name, from the label to the stat size of $size', ({ size, fontSize }) => {
    expect(getNameFit('payments', { ...plain, size, height: 200 }).fontSize).toBe(fontSize);
  });

  it('stays within the height of a short cell', () => {
    expect(getNameFit('payments', { ...plain, size: 'small', height: 40 }).fontSize).toBe('clamp(12px, 24.5cqi, 18px)');
  });

  it.each([
    { size: 'small', fontSize: 'clamp(12px, 24.5cqi, 36px)' },
    { size: 'medium', fontSize: 'clamp(12px, 24.5cqi, 19.5px)' },
    { size: 'large', fontSize: 'clamp(14px, 24.5cqi, 18px)' },
  ] as const)('leaves a line for the comparison unless it is beside the name: $size', ({ size, fontSize }) => {
    expect(getNameFit('payments', { ...plain, size, height: 64, hasComparison: true }).fontSize).toBe(fontSize);
  });

  it.each([
    { size: 'medium', fontSize: 'clamp(12px, 24.5cqi, 24px)', minWidth: 'min(100%, clamp(49px, 50%, 98px))' },
    { size: 'large', fontSize: 'clamp(14px, 24.5cqi, 24px)', minWidth: 'min(100%, clamp(58px, 50%, 98px))' },
  ] as const)('shares a $size cell with the chart', ({ size, fontSize, minWidth }) => {
    expect(getNameFit('payments', { ...plain, size, height: 200, hasChart: true })).toEqual({ fontSize, minWidth });
  });
});
