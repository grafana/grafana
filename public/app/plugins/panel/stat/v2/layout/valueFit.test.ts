import { createTheme, type DisplayValue, type FieldDisplay } from '@grafana/data';

import { fitValueGrid, fitValueType } from './valueFit';

const theme = createTheme();
const measureText = (text: string) => text.length * 0.6;

function makeValues(texts: string[], display?: Partial<DisplayValue>): FieldDisplay[] {
  return texts.map((text) => ({ name: text, field: {}, hasLinks: false, display: { text, numeric: 0, ...display } }));
}

describe('fitValueType', () => {
  it.each([
    { rule: 'keeps the full size while the line fits', size: 'small', width: 400, height: 49, fontSize: undefined },
    { rule: 'keeps the full size in a short panel', size: 'medium', width: 400, height: 64, fontSize: undefined },
    { rule: 'shrinks to the width', size: 'small', width: 166, height: 178, fontSize: 25 },
    { rule: 'shrinks to the height', size: 'small', width: 400, height: 45, fontSize: 33 },
    { rule: 'stops at the smallest readable type', size: 'small', width: 60, height: 20, fontSize: 14 },
    { rule: 'shares the height with a badge', size: 'small', width: 400, height: 70, fontSize: 41, percentChange: 1 },
    { rule: 'keeps a badge below off the edge', size: 'large', width: 400, height: 64, fontSize: 29, percentChange: 1 },
  ] as const)('$rule', ({ size, width, height, fontSize, percentChange }) => {
    const values = makeValues(['7', '1234567.89'], { percentChange });

    expect(fitValueType(theme, values, size, width, height, measureText)?.statFontSize).toBe(fontSize);
  });

  it('gives narrow digits the room of wide ones, so a refresh does not resize the value', () => {
    const measureWithoutOnes = (text: string) => measureText(text.replaceAll('1', ''));

    expect(fitValueType(theme, makeValues(['1111.11']), 'small', 120, 144, measureWithoutOnes)?.statFontSize).toBe(24);
  });
});

describe('fitValueGrid', () => {
  it.each([
    { result: 'keeps the design columns while values fit at full size', count: 4, minWidth: 186, minHeight: 24 },
    { result: 'picks the columns that allow the largest type', count: 45, minWidth: 106, minHeight: 24 },
    { result: 'uses the smallest readable cell when nothing fits', count: 1000, minWidth: 68, minHeight: 24 },
    { result: 'leaves room for a badge', count: 1000, minWidth: 80, minHeight: 40, percentChange: 0.5 },
  ])('$result', ({ count, percentChange, minWidth, minHeight }) => {
    const values = makeValues(Array(count).fill('7.08'), { suffix: ' m²', percentChange });

    expect(fitValueGrid(values, 'small', 745, 294, 176, measureText)).toEqual({ minWidth, minHeight });
  });
});
