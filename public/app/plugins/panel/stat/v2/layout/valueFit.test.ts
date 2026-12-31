import { createTheme } from '@grafana/data';

import { type CardContent, fitValueGrid, fitValueType } from './valueFit';

const oneEmWide: CardContent = { theme: createTheme(), size: 'small', text: 1, unit: 0 };
const badge = { width: 40, height: 16 };

describe('fitValueType', () => {
  it.each([
    { name: 'small value', size: 'small', width: 68, height: 49 },
    { name: 'small value with a badge', size: 'small', badge, width: 68, height: 77 },
    { name: 'medium value', size: 'medium', width: 88, height: 63 },
    { name: 'medium value with a badge', size: 'medium', badge, width: 88, height: 94 },
    { name: 'large value', size: 'large', width: 88, height: 63 },
    { name: 'large value with a badge', size: 'large', badge, width: 88, height: 79 },
  ] as const)('keeps the design type of a $name down to $width x $height', ({ name, width, height, ...content }) => {
    const card = { ...oneEmWide, ...content };

    expect(fitValueType(card, { width, height })).toBeUndefined();
    expect(fitValueType(card, { width: width - 1, height })).toBeDefined();
    expect(fitValueType(card, { width, height: height - 1 })).toBeDefined();
  });

  it.each([
    { width: 31, height: 100, statFontSize: 15 },
    { width: 30, height: 100, statFontSize: 14 },
    { width: 29, height: 100, statFontSize: 14 },
    { width: 100, height: 25, statFontSize: 15 },
    { width: 100, height: 24, statFontSize: 14 },
    { width: 100, height: 23, statFontSize: 14 },
  ])('shrinks a value in $width x $height to $statFontSize px, never below 14 px', ({ statFontSize, ...room }) => {
    expect(fitValueType(oneEmWide, room)).toMatchObject({ statFontSize });
  });

  it.each([
    { height: 45, statFontSize: 33, unitFontSize: 15 },
    { height: 24, statFontSize: 14, unitFontSize: 12 },
  ])('gives a $statFontSize px value a unit of $unitFontSize px', ({ height, ...type }) => {
    expect(fitValueType({ ...oneEmWide, unit: 1 }, { width: 200, height })).toMatchObject(type);
  });

  it.each([
    { name: 'shows', width: 56, height: 100, showBadge: true, statFontSize: 40 },
    { name: 'leaves out', width: 55, height: 100, showBadge: false, statFontSize: 39 },
    { name: 'shows', width: 100, height: 40, showBadge: true, statFontSize: 14 },
    { name: 'leaves out', width: 100, height: 39, showBadge: false, statFontSize: 28 },
  ])('$name the badge of a value in $width x $height', ({ name, width, height, ...type }) => {
    expect(fitValueType({ ...oneEmWide, badge }, { width, height })).toMatchObject(type);
  });
});

describe('fitValueGrid', () => {
  const fitGrid = (width: number, height: number, count: number, content?: Partial<CardContent>) =>
    fitValueGrid({ ...oneEmWide, ...content }, { width, height }, count, 176);

  it.each([
    { count: 4, width: 704, height: 294, columns: 4, minVizWidth: 176 },
    { count: 4, width: 703, height: 294, columns: 3, minVizWidth: 234 },
    { count: 20, width: 745, height: 294, columns: 4, minVizWidth: 186 },
    { count: 21, width: 745, height: 294, columns: 5, minVizWidth: 149 },
    { count: 21, width: 745, height: 339, columns: 4, minVizWidth: 186 },
    { count: 21, width: 745, height: 338, columns: 5, minVizWidth: 149 },
  ])('lays $count values out in $columns columns in $width x $height', ({ count, width, height, minVizWidth }) => {
    expect(fitGrid(width, height, count).minVizWidth).toBe(minVizWidth);
  });

  it('gives values that are too wide for the columns a row each', () => {
    expect(fitGrid(745, 294, 4, { text: 3.8 }).minVizWidth).toBe(186);
    expect(fitGrid(745, 294, 4, { text: 3.9 }).minVizWidth).toBe(745);
  });

  it('stops at the smallest cell for a 14 px value, so the panel scrolls', () => {
    expect(fitGrid(310, 240, 100)).toEqual({ minVizWidth: 31, minVizHeight: 24 });
    expect(fitGrid(310, 240, 101)).toEqual({ minVizWidth: 30, minVizHeight: 24 });
  });

  it('keeps room for the badge in the smallest cell', () => {
    expect(fitGrid(310, 240, 30, { badge })).toEqual({ minVizWidth: 62, minVizHeight: 40 });
    expect(fitGrid(310, 240, 31, { badge })).toEqual({ minVizWidth: 56, minVizHeight: 40 });
  });

  it('leaves the badge out of the cells when the panel itself has no room for it', () => {
    expect(fitGrid(310, 40, 2, { badge })).toEqual({ minVizWidth: 155, minVizHeight: 40 });
    expect(fitGrid(310, 39, 2, { badge })).toEqual({ minVizWidth: 155, minVizHeight: 24 });
  });
});
