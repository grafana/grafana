import {
  contrastingOverlay,
  darkenColor,
  emphasizeColor,
  intensifyColor,
  lightenColor,
  readableTextColor,
} from './cssColor';

type Channels = { l: number; c: number };

// jsdom doesn't compute relative color syntax, so these tests evaluate the lightness and chroma expressions of
// `oklch(from <color> calc(…) calc(…) h / alpha)` themselves. The expressions only use numbers, the l and c channels,
// + - * /, parentheses, and the calc and clamp functions.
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
    if (token === 'l' || token === 'c') {
      return channels[token];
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

// Splits `oklch(from <color> calc(…) calc(…) h / alpha)` into its color and its lightness and chroma expressions.
const parseRelativeColor = (css: string) => {
  const prefix = 'oklch(from ';
  const suffix = ' h / alpha)';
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

  expect(expressions).toHaveLength(2);
  return { color: body.slice(0, body.indexOf(' calc(')), expressions };
};

// Applies a cssColor function to a color given by its OKLCH lightness and chroma, and returns the lightness and chroma
// that a browser computes.
const compute = (fn: (color: string, coefficient: number) => string, channels: Channels, coefficient: number) => {
  const { expressions } = parseRelativeColor(fn(`oklch(${channels.l} ${channels.c} 30)`, coefficient));
  const [l, c] = expressions.map((expression) => evaluateExpression(expression, channels));
  return { l, c };
};

const expectChannels = (actual: Channels, expected: Channels) => {
  expect(actual.l).toBeCloseTo(expected.l, 6);
  expect(actual.c).toBeCloseTo(expected.c, 6);
};

const orange = { l: 0.6, c: 0.2 };

// The split between light and dark colors is at lightness 0.7937, where a gray has relative luminance 0.5.
const lightGray = { l: 0.8, c: 0 };
const darkGray = { l: 0.79, c: 0 };

describe('cssColor', () => {
  describe.each([
    ['darkenColor', darkenColor],
    ['lightenColor', lightenColor],
    ['intensifyColor', intensifyColor],
    ['emphasizeColor', emphasizeColor],
  ])('%s', (_, fn) => {
    it('builds the color from the input color, keeping its hue and alpha', () => {
      const css = fn('rgb(61 113 217 / 50%)', 0.25);
      expect(parseRelativeColor(css).color).toBe('rgb(61 113 217 / 50%)');
      expect(css.endsWith(' h / alpha)')).toBe(true);
    });

    it('leaves the color unchanged with a coefficient of 0', () => {
      expectChannels(compute(fn, orange, 0), orange);
    });
  });

  describe('darkenColor', () => {
    it('moves the lightness towards 0 and shrinks the chroma by the coefficient', () => {
      expectChannels(compute(darkenColor, orange, 0.25), { l: 0.45, c: 0.15 });
    });

    it('returns black with a coefficient of 1', () => {
      expectChannels(compute(darkenColor, orange, 1), { l: 0, c: 0 });
    });
  });

  describe('lightenColor', () => {
    it('moves the lightness towards 1 and shrinks the chroma by the coefficient', () => {
      expectChannels(compute(lightenColor, orange, 0.25), { l: 0.7, c: 0.15 });
    });

    it('returns white with a coefficient of 1', () => {
      expectChannels(compute(lightenColor, orange, 1), { l: 1, c: 0 });
    });
  });

  describe('emphasizeColor', () => {
    it('darkens a color lighter than 0.7937', () => {
      expectChannels(compute(emphasizeColor, lightGray, 0.5), { l: 0.4, c: 0 });
    });

    it('lightens a color at or below lightness 0.7937', () => {
      expectChannels(compute(emphasizeColor, darkGray, 0.5), { l: 0.895, c: 0 });
      expectChannels(compute(emphasizeColor, orange, 0.25), { l: 0.7, c: 0.15 });
    });
  });

  describe('intensifyColor', () => {
    it('lightens a color lighter than 0.7937', () => {
      expectChannels(compute(intensifyColor, lightGray, 0.5), { l: 0.9, c: 0 });
    });

    it('darkens a color at or below lightness 0.7937', () => {
      expectChannels(compute(intensifyColor, darkGray, 0.5), { l: 0.395, c: 0 });
      expectChannels(compute(intensifyColor, orange, 0.25), { l: 0.45, c: 0.15 });
    });
  });

  describe('readableTextColor', () => {
    // Splits `oklch(from <color> calc(…) 0 0)` into its color and its lightness expression.
    const parseText = (css: string) => {
      const match = css.match(/^oklch\(from (.+) (calc\(.+\)) 0 0\)$/);
      expect(match).not.toBeNull();
      const [, color, lightness] = match ?? [];
      return { color, lightness };
    };

    it('builds the text color from the input color, with no chroma and no alpha', () => {
      expect(parseText(readableTextColor('rgb(61 113 217)')).color).toBe('rgb(61 113 217)');
    });

    // A gray at lightness 0.5646 has relative luminance 0.18, where black and white text contrast equally.
    it('is black on a color lighter than 0.5646, such as a mid-tone blue that the overlay counts as dark', () => {
      const { lightness } = parseText(readableTextColor('#6e9fff'));
      expect(evaluateExpression(lightness, { l: 0.57, c: 0 })).toBe(0);
      expect(evaluateExpression(lightness, { l: 0.72, c: 0.15 })).toBe(0);
      expect(evaluateExpression(lightness, { l: 1, c: 0 })).toBe(0);
    });

    it('is white on a color at or below lightness 0.5646', () => {
      const { lightness } = parseText(readableTextColor('#1f62e0'));
      expect(evaluateExpression(lightness, { l: 0.56, c: 0 })).toBe(1);
      expect(evaluateExpression(lightness, { l: 0, c: 0 })).toBe(1);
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
      expect(evaluateExpression(lightness, { l: 1, c: 0 })).toBe(0);
    });

    it('is white for a color at or below lightness 0.7937', () => {
      const { lightness } = parseOverlay(contrastingOverlay('black', 0.15));
      expect(evaluateExpression(lightness, darkGray)).toBe(1);
      expect(evaluateExpression(lightness, orange)).toBe(1);
      expect(evaluateExpression(lightness, { l: 0, c: 0 })).toBe(1);
    });
  });
});
