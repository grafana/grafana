import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { createTheme, ThemeContext } from '@grafana/data';

import { BannerActionButton } from './BannerActionButton';

describe('BannerActionButton', () => {
  it('renders a button and calls onClick when clicked', async () => {
    const onClick = jest.fn();
    render(<BannerActionButton onClick={onClick}>Request increase</BannerActionButton>);
    await userEvent.click(screen.getByRole('button', { name: 'Request increase' }));
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it('does not call onClick when disabled', async () => {
    const onClick = jest.fn();
    render(
      <BannerActionButton onClick={onClick} disabled>
        Request increase
      </BannerActionButton>
    );
    await userEvent.click(screen.getByRole('button', { name: 'Request increase' }));
    expect(onClick).not.toHaveBeenCalled();
  });

  // jsdom doesn't compute relative colors such as the automatic label color, or apply :hover, so these read the
  // button's own CSS rules.
  const ruleStyle = (button: HTMLElement, pseudo = '') =>
    Array.from(document.styleSheets)
      .flatMap((sheet) => Array.from(sheet.cssRules))
      .find(
        (rule): rule is CSSStyleRule =>
          rule instanceof CSSStyleRule &&
          button.classList.contains(rule.selectorText.replace(/^\./, '').replace(pseudo, '')) &&
          rule.selectorText.endsWith(pseudo || button.classList[0])
      )?.style;

  // Black or white, whichever contrasts more with the fill: white scaled by 1 - (1 when the fill's relative luminance
  // is above 0.1791, else 0). cssColor.test.ts checks the threshold.
  const automaticLabel = (fill: string) => {
    const isWhite = '(1 - clamp(0, (y - 0.1791) * 1000000, 1))';
    return `color(from ${fill} xyz-d65 calc(0.9505 * ${isWhite}) calc(1 * ${isWhite}) calc(1.089 * ${isWhite}))`;
  };

  it.each(['error', 'warning', 'info', 'success'] as const)(
    'is filled with the text color of the %s severity when severity is set',
    (severity) => {
      const theme = createTheme();
      render(
        <ThemeContext.Provider value={theme}>
          <BannerActionButton severity={severity}>Request increase</BannerActionButton>
        </ThemeContext.Provider>
      );
      const button = screen.getByRole('button', { name: 'Request increase' });
      expect(button).toHaveStyle({ background: theme.colors[severity].text, border: '1px solid transparent' });
      expect(ruleStyle(button)?.color).toBe(automaticLabel(theme.colors[severity].text));
    }
  );

  it('is filled with customColor, with a black or white label, when customColor is set', () => {
    render(<BannerActionButton customColor="rgb(80, 65, 125)">Request increase</BannerActionButton>);
    const button = screen.getByRole('button', { name: 'Request increase' });
    expect(button).toHaveStyle({ background: 'rgb(80, 65, 125)', border: '1px solid transparent' });
    expect(ruleStyle(button)?.color).toBe(automaticLabel('rgb(80, 65, 125)'));
  });

  // The check for the type is the @ts-expect-error, which fails type checking if textColor becomes a public prop.
  it('takes its label color from the internal textColor that Banner sets', () => {
    render(
      // @ts-expect-error textColor is internal to Banner.
      <BannerActionButton customColor="rgb(80, 65, 125)" textColor="rgb(1, 2, 3)">
        Request increase
      </BannerActionButton>
    );
    expect(screen.getByRole('button', { name: 'Request increase' })).toHaveStyle({ color: 'rgb(1, 2, 3)' });
  });

  it('does not accept a severity and a customColor together', () => {
    render(
      // @ts-expect-error severity and customColor are mutually exclusive
      <BannerActionButton severity="info" customColor="rgb(80, 65, 125)">
        Request increase
      </BannerActionButton>
    );
    expect(screen.getByRole('button', { name: 'Request increase' })).toBeInTheDocument();
  });

  it('is filled black in a light theme without a severity or customColor', () => {
    render(
      <ThemeContext.Provider value={createTheme({ colors: { mode: 'light' } })}>
        <BannerActionButton>Request increase</BannerActionButton>
      </ThemeContext.Provider>
    );
    const button = screen.getByRole('button', { name: 'Request increase' });
    expect(button).toHaveStyle({ background: '#000000' });
    expect(ruleStyle(button)?.color).toBe(automaticLabel('#000000'));
  });

  it('is filled white in a dark theme without a severity or customColor', () => {
    render(<BannerActionButton>Request increase</BannerActionButton>);
    const button = screen.getByRole('button', { name: 'Request increase' });
    expect(button).toHaveStyle({ background: '#ffffff' });
    expect(ruleStyle(button)?.color).toBe(automaticLabel('#ffffff'));
  });

  describe('hover', () => {
    // On hover the fill moves 15% towards the opposite of its label, which raises their contrast in any theme: towards
    // black behind a light label and towards white behind a dark one. cssColor.test.ts checks the opposite's
    // threshold. The theme's solid-button shade, which follows the theme mode, lightened a dark fill towards a light
    // banner-colored label.
    const awayFrom = (label: string) => `oklch(from ${label} calc(1 - clamp(0, (l - 0.7937) * 1000000, 1)) 0 0 / 1)`;

    it.each([
      ['classic light', false, 'light'],
      ['classic dark', false, 'dark'],
      ['refresh light', true, 'light'],
      ['refresh dark', true, 'dark'],
    ] as const)('%s: moves the fill away from the automatic label, and keeps the label', (_, refresh, mode) => {
      const theme = createTheme({ colors: { mode } });
      theme.flags = { ...theme.flags, visualDesignRefresh: refresh };
      render(
        <ThemeContext.Provider value={theme}>
          <BannerActionButton customColor="#3d71d9">Request increase</BannerActionButton>
        </ThemeContext.Provider>
      );
      const hover = ruleStyle(screen.getByRole('button', { name: 'Request increase' }), ':hover');
      expect(hover?.background).toBe(`color-mix(in oklab, #3d71d9, ${awayFrom(automaticLabel('#3d71d9'))} 15%)`);
      expect(hover?.color).toBe(automaticLabel('#3d71d9'));
    });

    it.each([
      ['light', '#000000'],
      ['dark', '#ffffff'],
    ] as const)(
      'in a %s theme, moves the saturated foreground towards its label, as it cannot move further away',
      (mode, fill) => {
        render(
          <ThemeContext.Provider value={createTheme({ colors: { mode } })}>
            <BannerActionButton>Request increase</BannerActionButton>
          </ThemeContext.Provider>
        );
        const hover = ruleStyle(screen.getByRole('button', { name: 'Request increase' }), ':hover');
        expect(hover?.background).toBe(`color-mix(in srgb, ${fill}, ${automaticLabel(fill)} 15%)`);
        expect(hover?.color).toBe(automaticLabel(fill));
      }
    );

    it('moves the fill away from the internal textColor that Banner sets', () => {
      render(
        // @ts-expect-error textColor is internal to Banner.
        <BannerActionButton customColor="#3d71d9" textColor="rgb(250, 240, 240)">
          Request increase
        </BannerActionButton>
      );
      const hover = ruleStyle(screen.getByRole('button', { name: 'Request increase' }), ':hover');
      expect(hover?.background).toBe(`color-mix(in oklab, #3d71d9, ${awayFrom('rgb(250, 240, 240)')} 15%)`);
    });
  });
});
