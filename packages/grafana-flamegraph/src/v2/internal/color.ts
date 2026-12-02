/**
 * A minimal immutable color value covering the operations the flame graph renderer needs: construction from HSL,
 * RGB, or a CSS hex/rgb string; lighten/darken/brighten; and conversion to rgb/hex/hsl strings. It replaces
 * tinycolor2, and `interpolate` replaces the single d3-scale linear color scale. Algorithms mirror tinycolor's so
 * rendered colors match the v1 output.
 */
export class Color {
  private constructor(
    readonly r: number,
    readonly g: number,
    readonly b: number,
    readonly a = 1
  ) {}

  static rgb(r: number, g: number, b: number, a = 1): Color {
    return new Color(r, g, b, a);
  }

  /** h in [0, 360], s and l in [0, 100]. */
  static hsl(h: number, s: number, l: number, a = 1): Color {
    const [r, g, b] = hslToRgb(wrapHue(h) / 360, clamp(s, 0, 100) / 100, clamp(l, 0, 100) / 100);
    return new Color(r, g, b, a);
  }

  /** Parse "#rgb", "#rrggbb", "rgb(r, g, b)", or "rgba(r, g, b, a)". */
  static parse(input: string): Color {
    const s = input.trim();

    const hexMatch = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(s);
    if (hexMatch) {
      const hex = hexMatch[1];
      const full = hex.length === 3 ? hex.replace(/./g, (c) => c + c) : hex;
      return new Color(
        parseInt(full.slice(0, 2), 16),
        parseInt(full.slice(2, 4), 16),
        parseInt(full.slice(4, 6), 16)
      );
    }

    const rgbMatch = /^rgba?\(([^)]+)\)$/i.exec(s);
    if (rgbMatch) {
      const parts = rgbMatch[1].split(',').map((p) => parseFloat(p));
      return new Color(parts[0], parts[1], parts[2], parts[3] ?? 1);
    }

    throw new Error(`Color.parse: unsupported color "${input}"`);
  }

  clone(): Color {
    return new Color(this.r, this.g, this.b, this.a);
  }

  /** Add `amount` percent of 255 to each channel, clamped. Matches tinycolor's brighten. */
  brighten(amount = 10): Color {
    const delta = -Math.round((-255 * amount) / 100);
    return new Color(
      clampByte(Math.round(this.r) + delta),
      clampByte(Math.round(this.g) + delta),
      clampByte(Math.round(this.b) + delta),
      this.a
    );
  }

  lighten(amount = 10): Color {
    const { h, s, l } = this.toHsl();
    return Color.hsl(h, s, clamp(l + amount, 0, 100), this.a);
  }

  darken(amount = 10): Color {
    const { h, s, l } = this.toHsl();
    return Color.hsl(h, s, clamp(l - amount, 0, 100), this.a);
  }

  /** Returns h in [0, 360], s and l in [0, 100]. */
  toHsl(): { h: number; s: number; l: number } {
    const r = clampByte(this.r) / 255;
    const g = clampByte(this.g) / 255;
    const b = clampByte(this.b) / 255;
    const max = Math.max(r, g, b);
    const min = Math.min(r, g, b);
    const l = (max + min) / 2;
    let h = 0;
    let s = 0;

    if (max !== min) {
      const d = max - min;
      s = l > 0.5 ? d / (2 - max - min) : d / (max + min);
      switch (max) {
        case r:
          h = (g - b) / d + (g < b ? 6 : 0);
          break;
        case g:
          h = (b - r) / d + 2;
          break;
        default:
          h = (r - g) / d + 4;
          break;
      }
      h /= 6;
    }

    return { h: h * 360, s: s * 100, l: l * 100 };
  }

  toRgbString(): string {
    const r = clampByte(Math.round(this.r));
    const g = clampByte(Math.round(this.g));
    const b = clampByte(Math.round(this.b));
    return this.a < 1 ? `rgba(${r}, ${g}, ${b}, ${this.a})` : `rgb(${r}, ${g}, ${b})`;
  }

  toHexString(): string {
    const hex = (n: number) => clampByte(Math.round(n)).toString(16).padStart(2, '0');
    return `#${hex(this.r)}${hex(this.g)}${hex(this.b)}`;
  }

  toHslString(): string {
    const { h, s, l } = this.toHsl();
    const hr = Math.round(h);
    const sr = Math.round(s);
    const lr = Math.round(l);
    return this.a < 1 ? `hsla(${hr}, ${sr}%, ${lr}%, ${this.a})` : `hsl(${hr}, ${sr}%, ${lr}%)`;
  }

  toString(): string {
    return this.toRgbString();
  }
}

/**
 * Piecewise-linear interpolation across color stops in sRGB, mapping `value` through `domain` (same length as
 * `stops`, ascending). Matches a d3 scaleLinear over a color range: it extrapolates past the end segments rather
 * than clamping the input, and channels are clamped only when serialized.
 */
export function interpolate(stops: Color[], domain: number[], value: number): Color {
  let i = 1;
  while (i < domain.length - 1 && value > domain[i]) {
    i++;
  }
  const t = (value - domain[i - 1]) / (domain[i] - domain[i - 1]);
  const a = stops[i - 1];
  const b = stops[i];
  return Color.rgb(a.r + (b.r - a.r) * t, a.g + (b.g - a.g) * t, a.b + (b.b - a.b) * t);
}

function hslToRgb(h: number, s: number, l: number): [number, number, number] {
  if (s === 0) {
    const v = l * 255;
    return [v, v, v];
  }
  const q = l < 0.5 ? l * (1 + s) : l + s - l * s;
  const p = 2 * l - q;
  return [hue2rgb(p, q, h + 1 / 3) * 255, hue2rgb(p, q, h) * 255, hue2rgb(p, q, h - 1 / 3) * 255];
}

function hue2rgb(p: number, q: number, t: number): number {
  if (t < 0) {
    t += 1;
  }
  if (t > 1) {
    t -= 1;
  }
  if (t < 1 / 6) {
    return p + (q - p) * 6 * t;
  }
  if (t < 1 / 2) {
    return q;
  }
  if (t < 2 / 3) {
    return p + (q - p) * (2 / 3 - t) * 6;
  }
  return p;
}

function clamp(n: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, n));
}

// `n || 0` coerces NaN to 0 the way d3's channel formatter does, so a degenerate diff (0/0) serializes to a
// channel of 0 rather than NaN. Infinities fall through to the clamp.
function clampByte(n: number): number {
  return clamp(n || 0, 0, 255);
}

function wrapHue(h: number): number {
  return ((h % 360) + 360) % 360;
}
