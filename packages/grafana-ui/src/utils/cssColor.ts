// CSS versions of colorManipulator's darken and lighten, and color helpers built the same way. They use CSS relative
// color syntax, so they accept any CSS color, including theme colors that are only resolved in the browser, and keep
// its alpha. Darkening and lightening mix the color with black or white in OKLab, a perceptual color space: the lightness
// moves towards 0 or 1 and the a and b channels shrink by the same amount. They don't use OKLCH, whose hue is unstable
// for a near-gray, so that some browsers tint a near-gray towards pink when its lightness changes.

// 1 when value is greater than threshold, otherwise 0.
const isGreaterThan = (value: string, threshold: number) => `clamp(0, (${value} - ${threshold}) * 1000000, 1)`;

// The OKLCH lightness of a gray whose relative luminance is 0.5, the cube root of 0.5. Colors lighter than this count as
// light, so that grays split where they did when the split used relative luminance.
const LIGHT_THRESHOLD = 0.7937;

const fromLightness = (color: string, lightness: string, coefficient: number) =>
  `oklab(from ${color} calc(${lightness}) calc(a * ${1 - coefficient}) calc(b * ${1 - coefficient}) / alpha)`;

/** Moves a color towards black by the coefficient, from 0 to 1. */
export const darkenColor = (color: string, coefficient: number) =>
  fromLightness(color, `l * ${1 - coefficient}`, coefficient);

/** Moves a color towards white by the coefficient, from 0 to 1. */
export const lightenColor = (color: string, coefficient: number) =>
  fromLightness(color, `l + (1 - l) * ${coefficient}`, coefficient);

/** Black for a light color and white for any other, at the given alpha: an overlay that contrasts with the color. */
export const contrastingOverlay = (color: string, alpha: number) =>
  `oklch(from ${color} calc(1 - ${isGreaterThan('l', LIGHT_THRESHOLD)}) 0 0 / ${alpha})`;

// The relative luminance at which black and white text have the same contrast ratio, 4.58:1: the Y that solves
// (Y + 0.05) / 0.05 = 1.05 / (Y + 0.05). Above it black text contrasts more, and below it white text does. CIE XYZ's Y
// channel is the relative luminance, so the split uses it, not a perceptual lightness: a split at the OKLCH lightness
// of the gray with that luminance gives a saturated purple such as #9c06ff black text at 3.88:1, not white at 5.41:1.
const READABLE_LUMINANCE = 0.1791;

// The CIE XYZ (D65) coordinates of white. Scaled by 0, they give black.
const WHITE_XYZ = { x: 0.9505, y: 1, z: 1.089 };

/** Black or white, whichever text color contrasts more with the color as a background. */
export const readableTextColor = (color: string) => {
  const isWhite = `(1 - ${isGreaterThan('y', READABLE_LUMINANCE)})`;
  const channels = [WHITE_XYZ.x, WHITE_XYZ.y, WHITE_XYZ.z].map((channel) => `calc(${channel} * ${isWhite})`);

  return `color(from ${color} xyz-d65 ${channels.join(' ')})`;
};
