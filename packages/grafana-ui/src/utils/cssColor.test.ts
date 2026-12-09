import { contrastingOverlay, darkenColor, lightenColor, readableTextColor } from './cssColor';

// The channels of a relative color that the expressions read: OKLab's l, a and b, and CIE XYZ's y.
type Channels = Partial<Record<'l' | 'a' | 'b' | 'y', number>>;

// jsdom doesn't compute relative color syntax, so these tests evaluate the channel expressions of the relative colors
// themselves. The expressions only use numbers, channel names, + - * /, parentheses, and the calc and clamp functions.
const evaluateExpression = (expression: string, channels: Channels): number => {
  const tokens = expression.match(/\d*\.?\d+|[a-z]+|[-+*/(),]/g) ?? [];
  let position = 0;

  const next = () => tokens[position++];
  const peek = () => tokens[position];
  const consume = (token: string) => {
    if (next() !== token) {
      throw new Error(`Expected ${token} at token ${position} of ${expression}`);
    }
  };

  const parseArguments = () => {
    consume('(');
    const args = [parseSum()];
    while (peek() === ',') {
      next();
      args.push(parseSum());
    }
    consume(')');
    return args;
  };

  const parseFactor = (): number => {
    const token = next();

    if (token === '-') {
      return -parseFactor();
    }
    if (token === '(') {
      const value = parseSum();
      consume(')');
      return value;
    }
    if (token === 'l' || token === 'a' || token === 'b' || token === 'y') {
      const value = channels[token];
      if (value === undefined) {
        throw new Error(`No value for channel ${token} in ${expression}`);
      }
      return value;
    }
    if (token === 'calc') {
      const [value] = parseArguments();
      return value;
    }
    if (token === 'clamp') {
      const [min, value, max] = parseArguments();
      return Math.min(Math.max(value, min), max);
    }
    if (token !== undefined && /^[\d.]/.test(token)) {
      return Number(token);
    }

    throw new Error(`Unexpected token ${token} in ${expression}`);
  };

  const parseProduct = () => {
    let value = parseFactor();
    while (peek() === '*' || peek() === '/') {
      value = next() === '*' ? value * parseFactor() : value / parseFactor();
    }
    return value;
  };

  const parseSum = (): number => {
    let value = parseProduct();
    while (peek() === '+' || peek() === '-') {
      value = next() === '+' ? value + parseProduct() : value - parseProduct();
    }
    return value;
  };

  const value = parseSum();
  if (position !== tokens.length) {
    throw new Error(`Unparsed tokens after token ${position} in ${expression}`);
  }
  return value;
};

// Splits `<prefix><color> calc(…) … calc(…)<suffix>` into its color and its top-level calc expressions.
const parseRelativeColor = (css: string, prefix: string, suffix: string) => {
  expect(css.startsWith(prefix)).toBe(true);
  expect(css.endsWith(suffix)).toBe(true);

  const body = css.slice(prefix.length, -suffix.length);
  const expressions: string[] = [];
  let depth = 0;
  let start = -1;

  for (let index = 0; index < body.length; index++) {
    if (depth === 0 && body.startsWith('calc(', index)) {
      start = index;
    }
    if (body[index] === '(') {
      depth++;
    } else if (body[index] === ')') {
      depth--;
      if (depth === 0 && start !== -1) {
        expressions.push(body.slice(start, index + 1));
        start = -1;
      }
    }
  }

  return { color: body.slice(0, body.indexOf(' calc(')), expressions };
};

const OKLAB_PREFIX = 'oklab(from ';
const OKLAB_SUFFIX = ' / alpha)';

type Lab = { l: number; a: number; b: number };

// Applies darkenColor or lightenColor to a color given by its OKLab channels, and returns the channels that a browser
// computes.
const compute = (fn: (color: string, coefficient: number) => string, channels: Lab, coefficient: number): Lab => {
  const css = fn(`oklab(${channels.l} ${channels.a} ${channels.b})`, coefficient);
  const { expressions } = parseRelativeColor(css, OKLAB_PREFIX, OKLAB_SUFFIX);
  expect(expressions).toHaveLength(3);
  const [l, a, b] = expressions.map((expression) => evaluateExpression(expression, channels));
  return { l, a, b };
};

const expectChannels = (actual: Lab, expected: Lab) => {
  expect(actual.l).toBeCloseTo(expected.l, 6);
  expect(actual.a).toBeCloseTo(expected.a, 6);
  expect(actual.b).toBeCloseTo(expected.b, 6);
};

const orange = { l: 0.6, a: 0.12, b: 0.16 };

// The split between light and dark colors is at lightness 0.7937, where a gray has relative luminance 0.5.
const lightGray = { l: 0.8, a: 0, b: 0 };
const darkGray = { l: 0.79, a: 0, b: 0 };

describe('cssColor', () => {
  describe.each([
    ['darkenColor', darkenColor],
    ['lightenColor', lightenColor],
  ])('%s', (_, fn) => {
    it('builds the color from the input color in OKLab, keeping its alpha', () => {
      const css = fn('rgb(61 113 217 / 50%)', 0.25);
      expect(parseRelativeColor(css, OKLAB_PREFIX, OKLAB_SUFFIX).color).toBe('rgb(61 113 217 / 50%)');
    });

    it('leaves the color unchanged with a coefficient of 0', () => {
      expectChannels(compute(fn, orange, 0), orange);
    });

    it('keeps a gray gray, with no a or b', () => {
      const { a, b } = compute(fn, darkGray, 0.25);
      expect(a).toBe(0);
      expect(b).toBe(0);
    });
  });

  describe('darkenColor', () => {
    it('moves the lightness towards 0 and shrinks a and b by the coefficient', () => {
      expectChannels(compute(darkenColor, orange, 0.25), { l: 0.45, a: 0.09, b: 0.12 });
    });

    it('returns black with a coefficient of 1', () => {
      expectChannels(compute(darkenColor, orange, 1), { l: 0, a: 0, b: 0 });
    });
  });

  describe('lightenColor', () => {
    it('moves the lightness towards 1 and shrinks a and b by the coefficient', () => {
      expectChannels(compute(lightenColor, orange, 0.25), { l: 0.7, a: 0.09, b: 0.12 });
    });

    it('returns white with a coefficient of 1', () => {
      expectChannels(compute(lightenColor, orange, 1), { l: 1, a: 0, b: 0 });
    });
  });

  describe('readableTextColor', () => {
    const XYZ_PREFIX = 'color(from ';
    const white = [0.9505, 1, 1.089];
    const black = [0, 0, 0];

    // Returns the CIE XYZ coordinates of the text color on a background of the given relative luminance.
    const textOn = (background: string, luminance: number) => {
      const { color, expressions } = parseRelativeColor(readableTextColor(background), XYZ_PREFIX, ')');
      expect(color).toBe(`${background} xyz-d65`);
      expect(expressions).toHaveLength(3);
      return expressions.map((expression) => evaluateExpression(expression, { y: luminance }));
    };

    // Black and white text have the same contrast on a relative luminance of 0.1791.
    it('is black on a background whose relative luminance is above 0.1791', () => {
      expect(textOn('#6e9fff', 0.18)).toEqual(black);
      expect(textOn('#6e9fff', 0.34)).toEqual(black);
      expect(textOn('white', 1)).toEqual(black);
    });

    it('is white on a background whose relative luminance is at or below 0.1791', () => {
      expect(textOn('#1f62e0', 0.17)).toEqual(white);
      expect(textOn('black', 0)).toEqual(white);
    });

    // #9c06ff has an OKLCH lightness of 0.5647, above that of the gray with a luminance of 0.1791, but a relative
    // luminance of 0.144, so white text contrasts more: 5.41:1 against 3.88:1 for black.
    it('is white on a saturated purple that a lightness split counts as light', () => {
      expect(textOn('#9c06ff', 0.144)).toEqual(white);
    });
  });

  describe('contrastingOverlay', () => {
    // Splits `oklch(from <color> calc(…) 0 0 / <alpha>)` into its color, its lightness expression and its alpha.
    const parseOverlay = (css: string) => {
      const match = css.match(/^oklch\(from (.+) (calc\(.+\)) 0 0 \/ ([\d.]+)\)$/);
      expect(match).not.toBeNull();
      const [, color, lightness, alpha] = match ?? [];
      return { color, lightness, alpha: Number(alpha) };
    };

    it('builds the overlay from the input color, with no chroma and the given alpha', () => {
      const { color, alpha } = parseOverlay(contrastingOverlay('rgb(61 113 217)', 0.15));
      expect(color).toBe('rgb(61 113 217)');
      expect(alpha).toBe(0.15);
    });

    it('is black for a color lighter than 0.7937', () => {
      const { lightness } = parseOverlay(contrastingOverlay('white', 0.15));
      expect(evaluateExpression(lightness, lightGray)).toBe(0);
      expect(evaluateExpression(lightness, { l: 1 })).toBe(0);
    });

    it('is white for a color at or below lightness 0.7937', () => {
      const { lightness } = parseOverlay(contrastingOverlay('black', 0.15));
      expect(evaluateExpression(lightness, darkGray)).toBe(1);
      expect(evaluateExpression(lightness, { l: 0.6 })).toBe(1);
      expect(evaluateExpression(lightness, { l: 0 })).toBe(1);
    });
  });
});
