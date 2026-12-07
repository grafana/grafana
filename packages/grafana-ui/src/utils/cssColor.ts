// CSS versions of colorManipulator's darken, lighten and emphasize. They use CSS relative color syntax in OKLCH, a
// perceptual color space, so they accept any CSS color and keep its hue and alpha. Darkening and lightening move the
// lightness towards black or white and shrink the chroma by the same amount, as mixing with black or white in OKLab
// does, so that the result stays in gamut and reaches black or white with a coefficient of 1.

// 1 when value is greater than threshold, otherwise 0.
const isGreaterThan = (value: string, threshold: number) => `clamp(0, (${value} - ${threshold}) * 1000000, 1)`;

// The OKLCH lightness of a gray whose relative luminance is 0.5, the cube root of 0.5. Colors lighter than this count as
// light, so that grays split where they did when the split used relative luminance.
const LIGHT_THRESHOLD = 0.7937;

const darkenLightness = (coefficient: number) => `l * ${1 - coefficient}`;
const lightenLightness = (coefficient: number) => `(l + (1 - l) * ${coefficient})`;

const fromLightness = (color: string, lightness: string, coefficient: number) =>
  `oklch(from ${color} calc(${lightness}) calc(c * ${1 - coefficient}) h / alpha)`;

/** Moves a color towards black by the coefficient, from 0 to 1. */
export const darkenColor = (color: string, coefficient: number) =>
  fromLightness(color, darkenLightness(coefficient), coefficient);

/** Moves a color towards white by the coefficient, from 0 to 1. */
export const lightenColor = (color: string, coefficient: number) =>
  fromLightness(color, lightenLightness(coefficient), coefficient);

/** Lightens a light color and darkens any other color, by the coefficient. */
export const intensifyColor = (color: string, coefficient: number) => {
  const isLight = isGreaterThan('l', LIGHT_THRESHOLD);

  return fromLightness(
    color,
    `${isLight} * ${lightenLightness(coefficient)} + (1 - ${isLight}) * ${darkenLightness(coefficient)}`,
    coefficient
  );
};

/** Black for a light color and white for any other, at the given alpha: an overlay that contrasts with the color. */
export const contrastingOverlay = (color: string, alpha: number) =>
  `oklch(from ${color} calc(1 - ${isGreaterThan('l', LIGHT_THRESHOLD)}) 0 0 / ${alpha})`;

// The OKLCH lightness of a gray whose relative luminance is 0.18, the cube root of 0.18. Black and white text have the
// same contrast on that gray, so above it black text contrasts more, and below it white text does.
const READABLE_THRESHOLD = 0.5646;

/** Black or white, whichever text color contrasts more with the color as a background. */
export const readableTextColor = (color: string) =>
  `oklch(from ${color} calc(1 - ${isGreaterThan('l', READABLE_THRESHOLD)}) 0 0)`;

/** Darkens a light color and lightens any other color, by the coefficient. */
export const emphasizeColor = (color: string, coefficient: number) => {
  const isLight = isGreaterThan('l', LIGHT_THRESHOLD);

  return fromLightness(
    color,
    `${isLight} * ${darkenLightness(coefficient)} + (1 - ${isLight}) * ${lightenLightness(coefficient)}`,
    coefficient
  );
};
