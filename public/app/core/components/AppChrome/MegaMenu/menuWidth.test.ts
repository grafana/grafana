import { clampMenuWidth, getMaxMenuWidth, toCssWidth } from './menuWidth';

describe('menu width limits', () => {
  it('leaves 60% of a narrow window to the page', () => {
    expect(getMaxMenuWidth(1000)).toBe(400);
    expect(getMaxMenuWidth(800)).toBe(320);
  });

  it('caps the width on a wide window and never goes below the minimum', () => {
    expect(getMaxMenuWidth(3000)).toBe(560);
    expect(getMaxMenuWidth(300)).toBe(240);
  });

  it('holds a width between the minimum and maximum', () => {
    expect(clampMenuWidth(1000)).toBe(560);
    expect(clampMenuWidth(100)).toBe(240);
    expect(clampMenuWidth(400.4)).toBe(400);
  });

  it('leaves the window to cap a saved width in CSS', () => {
    expect(toCssWidth(500)).toBe('clamp(240px, 500px, 40vw)');
  });
});
