import { type FieldDisplay } from '@grafana/data';

import { getNameAlignmentFactors, getNameFontSize } from './nameFontSize';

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

describe('getNameFontSize', () => {
  it('fills the width with the name, up to the stat size', () => {
    expect(getNameFontSize('payments', 200, false)).toBe('clamp(12px, 24.5cqi, 44px)');
  });

  it('stays within the height of a short cell', () => {
    expect(getNameFontSize('payments', 40, false)).toBe('clamp(12px, 24.5cqi, 18px)');
  });

  it('leaves room for a chart', () => {
    expect(getNameFontSize('payments', 200, true)).toBe('clamp(12px, 24.5cqi, 20px)');
  });
});
