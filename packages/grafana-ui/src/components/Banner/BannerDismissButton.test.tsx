import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { createTheme, ThemeContext } from '@grafana/data';

import { BannerDismissButton } from './BannerDismissButton';

// jsdom doesn't apply :hover, so these read the button's :hover rule.
const hoverRule = (button: HTMLElement) =>
  Array.from(document.styleSheets)
    .flatMap((sheet) => Array.from(sheet.cssRules))
    .find(
      (rule): rule is CSSStyleRule =>
        rule instanceof CSSStyleRule &&
        rule.selectorText.endsWith(':hover') &&
        button.classList.contains(rule.selectorText.replace(/^\./, '').replace(/:hover$/, ''))
    )?.style;
const hoverBackground = (button: HTMLElement) => hoverRule(button)?.background;

describe('BannerDismissButton', () => {
  it('renders a button and calls onClick when clicked', async () => {
    const onClick = jest.fn();
    render(
      <BannerDismissButton color="#3d71d9" onClick={onClick}>
        Dismiss
      </BannerDismissButton>
    );
    await userEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it('always renders a button element', () => {
    render(<BannerDismissButton color="#3d71d9">Dismiss</BannerDismissButton>);
    expect(screen.getByRole('button', { name: 'Dismiss' }).tagName).toBe('BUTTON');
  });

  it('renders a button element even when an `as` prop gets past the types', () => {
    render(
      // @ts-expect-error BannerDismissButton has no `as` prop, so it cannot render as an anchor
      <BannerDismissButton color="#3d71d9" as="a">
        Dismiss
      </BannerDismissButton>
    );
    expect(screen.getByRole('button', { name: 'Dismiss' }).tagName).toBe('BUTTON');
  });

  it('renders with a color in any CSS color format, such as oklch()', () => {
    render(<BannerDismissButton color="oklch(49.1% 0.1174 292.58)">Dismiss</BannerDismissButton>);
    expect(screen.getByRole('button', { name: 'Dismiss' })).toBeInTheDocument();
  });

  it('is an outline in the given color, with a transparent background', () => {
    render(<BannerDismissButton color="rgb(61, 113, 217)">Dismiss</BannerDismissButton>);
    expect(screen.getByRole('button', { name: 'Dismiss' })).toHaveStyle({
      background: 'transparent',
      border: '1px solid rgb(61, 113, 217)',
      color: 'rgb(61, 113, 217)',
    });
  });

  it('takes a 15% tint of its color on hover', () => {
    render(<BannerDismissButton color="#3d71d9">Dismiss</BannerDismissButton>);
    expect(hoverBackground(screen.getByRole('button', { name: 'Dismiss' }))).toBe(
      'color-mix(in srgb, #3d71d9 15%, transparent)'
    );
  });

  // A mid-tone label such as #3d71d9 counts as dark, so moving it by its own lightness would darken it towards a dark
  // banner. The direction follows the theme mode instead. cssColor.test.ts checks lightenColor and darkenColor.
  it.each([
    ['dark', 'lightens', 'oklab(from #3d71d9 calc(l + (1 - l) * 0.25) calc(a * 0.75) calc(b * 0.75) / alpha)'],
    ['light', 'darkens', 'oklab(from #3d71d9 calc(l * 0.75) calc(a * 0.75) calc(b * 0.75) / alpha)'],
  ] as const)('in a %s theme, %s its border and text on hover, away from the banner', (mode, _, expected) => {
    render(
      <ThemeContext.Provider value={createTheme({ colors: { mode } })}>
        <BannerDismissButton color="#3d71d9">Dismiss</BannerDismissButton>
      </ThemeContext.Provider>
    );
    const hover = hoverRule(screen.getByRole('button', { name: 'Dismiss' }));
    expect(hover?.color).toBe(expected);
    expect(hover?.getPropertyValue('border-color')).toBe(expected);
  });

  it('keeps its border and text on hover on a saturated background, where the overlay raises the contrast', () => {
    render(
      <BannerDismissButton color="#ffffff" saturated>
        Dismiss
      </BannerDismissButton>
    );
    const hover = hoverRule(screen.getByRole('button', { name: 'Dismiss' }));
    expect(hover?.color).toBe('#ffffff');
  });

  // cssColor.test.ts checks that this is black at 15% behind a light color.
  it('takes the contrasting overlay of its color on hover on a saturated background', () => {
    render(
      <BannerDismissButton color="#ffffff" saturated>
        Dismiss
      </BannerDismissButton>
    );
    expect(hoverBackground(screen.getByRole('button', { name: 'Dismiss' }))).toBe(
      'oklch(from #ffffff calc(1 - clamp(0, (l - 0.7937) * 1000000, 1)) 0 0 / 0.15)'
    );
  });
});
