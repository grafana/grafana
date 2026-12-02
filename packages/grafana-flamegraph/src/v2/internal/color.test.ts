import { scaleLinear } from 'd3-scale';
import tinycolor from 'tinycolor2';

import { Color, interpolate } from './color';

// These assert parity against the libraries the Color util replaces (tinycolor2, d3-scale), for exactly the
// operations the flame graph renderer uses. Both libraries are still installed for the v1 code path.

describe('Color parity with tinycolor2', () => {
  const hslSamples: Array<[number, number, number]> = [
    [24, 69, 60],
    [194, 52, 61],
    [305, 63, 79],
    [47, 100, 73],
    [0, 0, 50],
  ];

  it.each(hslSamples)('hsl(%i, %i%, %i%) matches toHslString and toHexString', (h, s, l) => {
    const mine = Color.hsl(h, s, l);
    const theirs = tinycolor({ h, s, l });
    expect(mine.toHslString()).toBe(theirs.toHslString());
    expect(mine.toHexString()).toBe(theirs.toHexString());
  });

  it.each(hslSamples)('brighten(15) of hsl(%i, %i%, %i%) matches', (h, s, l) => {
    const mine = Color.hsl(h, s, l).clone().brighten(15);
    const theirs = tinycolor({ h, s, l }).clone().brighten(15);
    expect(mine.toHexString()).toBe(theirs.toHexString());
  });

  // lighten/darken go through tinycolor's lossy percentage path (it truncates HSL percentages to two decimals), so
  // we allow a one-unit-per-channel difference rather than replicate that quirk.
  it.each(hslSamples)('lighten(15) of hsl(%i, %i%, %i%) matches within 1', (h, s, l) => {
    expectChannelsWithin1(Color.hsl(h, s, l).lighten(15).toHexString(), tinycolor({ h, s, l }).lighten(15).toHexString());
  });

  it('parses hex and rgb and round-trips darken/lighten like tinycolor within 1', () => {
    expectChannelsWithin1(Color.parse('#181b1f').darken(10).toHexString(), tinycolor('#181b1f').darken(10).toHexString());
    expectChannelsWithin1(Color.parse('#e0e0e0').lighten(10).toHexString(), tinycolor('#e0e0e0').lighten(10).toHexString());
    expect(Color.parse('rgb(78, 146, 249)').toHexString()).toBe(tinycolor('rgb(78, 146, 249)').toHexString());
  });

  it('builds a gradient-ready rgb string from rgb input', () => {
    expect(Color.rgb(183, 219, 171).toString()).toBe('rgb(183, 219, 171)');
  });
});

function expectChannelsWithin1(a: string, b: string) {
  const ca = Color.parse(a);
  const cb = Color.parse(b);
  expect(Math.abs(ca.r - cb.r)).toBeLessThanOrEqual(1);
  expect(Math.abs(ca.g - cb.g)).toBeLessThanOrEqual(1);
  expect(Math.abs(ca.b - cb.b)).toBeLessThanOrEqual(1);
}

describe('interpolate parity with d3 scaleLinear', () => {
  const stops = ['rgb(0, 170, 0)', 'rgb(148, 142, 142)', 'rgb(200, 0, 0)'];
  const domain = [-100, 0, 100];
  const scale = scaleLinear<string>().domain(domain).range(stops);
  const colors = stops.map((s) => Color.parse(s));

  it.each([-100, -50, -10, 0, 25, 60, 100])('matches d3 at %i', (value) => {
    const mine = interpolate(colors, domain, value).toRgbString();
    const theirs = tinycolor(scale(value)).toRgbString();
    expect(mine).toBe(theirs);
  });

  it.each([-300, -250, 180, 250])('extrapolates past the domain like d3 at %i', (value) => {
    const mine = interpolate(colors, domain, value).toRgbString();
    const theirs = tinycolor(scale(value)).toRgbString();
    expect(mine).toBe(theirs);
  });
});
