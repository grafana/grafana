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

  it.each(['error', 'warning', 'info', 'success'] as const)(
    'uses the border and text colors of the %s severity when severity is set',
    (severity) => {
      const theme = createTheme();
      render(
        <ThemeContext.Provider value={theme}>
          <BannerActionButton severity={severity}>Request increase</BannerActionButton>
        </ThemeContext.Provider>
      );
      expect(screen.getByRole('button', { name: 'Request increase' })).toHaveStyle({
        background: 'transparent',
        border: `1px solid ${theme.colors[severity].border}`,
        color: theme.colors[severity].text,
      });
    }
  );

  it('uses customColor for the border and text when customColor is set', () => {
    render(<BannerActionButton customColor="rgb(80, 65, 125)">Request increase</BannerActionButton>);
    expect(screen.getByRole('button', { name: 'Request increase' })).toHaveStyle({
      background: 'transparent',
      border: '1px solid rgb(80, 65, 125)',
      color: 'rgb(80, 65, 125)',
    });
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

  it('has a black border and black text in a light theme without a severity or customColor', () => {
    render(
      <ThemeContext.Provider value={createTheme({ colors: { mode: 'light' } })}>
        <BannerActionButton>Request increase</BannerActionButton>
      </ThemeContext.Provider>
    );
    expect(screen.getByRole('button', { name: 'Request increase' })).toHaveStyle({
      background: 'transparent',
      border: '1px solid #000000',
      color: '#000000',
    });
  });

  it('has a transparent background, a white border and white text in a dark theme without a severity or customColor', () => {
    render(<BannerActionButton>Request increase</BannerActionButton>);
    expect(screen.getByRole('button', { name: 'Request increase' })).toHaveStyle({
      background: 'transparent',
      border: '1px solid #ffffff',
      color: '#ffffff',
    });
  });

  describe('hover background', () => {
    // jsdom doesn't apply :hover, so these read the background of the button's :hover rule.
    const hoverBackground = (button: HTMLElement) => {
      const rule = Array.from(document.styleSheets)
        .flatMap((sheet) => Array.from(sheet.cssRules))
        .find(
          (r): r is CSSStyleRule =>
            r instanceof CSSStyleRule &&
            r.selectorText.endsWith(':hover') &&
            button.classList.contains(r.selectorText.replace(/^\./, '').replace(/:hover$/, ''))
        );
      return rule?.style.background;
    };

    it('takes a 15% tint of customColor on a pale background', () => {
      render(<BannerActionButton customColor="#ffffff">Request increase</BannerActionButton>);
      expect(hoverBackground(screen.getByRole('button', { name: 'Request increase' }))).toBe(
        'color-mix(in srgb, #ffffff 15%, transparent)'
      );
    });

    it('takes the contrasting overlay of customColor on a saturated background', () => {
      render(
        <BannerActionButton customColor="#ffffff" saturated>
          Request increase
        </BannerActionButton>
      );
      // cssColor.test.ts checks that this is black at 15% behind a light color.
      expect(hoverBackground(screen.getByRole('button', { name: 'Request increase' }))).toBe(
        'oklch(from #ffffff calc(1 - clamp(0, (l - 0.7937) * 1000000, 1)) 0 0 / 0.15)'
      );
    });

    it('takes the contrasting overlay without a severity or customColor, as that is for a saturated background', () => {
      render(
        <ThemeContext.Provider value={createTheme({ colors: { mode: 'light' } })}>
          <BannerActionButton>Request increase</BannerActionButton>
        </ThemeContext.Provider>
      );
      expect(hoverBackground(screen.getByRole('button', { name: 'Request increase' }))).toBe(
        'oklch(from #000000 calc(1 - clamp(0, (l - 0.7937) * 1000000, 1)) 0 0 / 0.15)'
      );
    });

    // The check is the @ts-expect-error, which fails type checking if saturated is accepted with a severity.
    it('takes saturated only with customColor', () => {
      // @ts-expect-error saturated only applies to customColor.
      render(<BannerActionButton severity="error" saturated />);
      expect(screen.getByRole('button')).toBeInTheDocument();
    });
  });
});
