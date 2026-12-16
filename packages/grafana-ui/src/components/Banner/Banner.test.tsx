import { render, screen, within } from '@testing-library/react';

import { createTheme, type GrafanaTheme2, ThemeContext } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';

import { BannerActionButton } from '../BannerActionButton/BannerActionButton';
import { Button } from '../Button/Button';
import { Stack } from '../Layout/Stack/Stack';
import { LinkButton } from '../LinkButton/LinkButton';
import { Tooltip } from '../Tooltip/Tooltip';

import { Banner } from './Banner';

const withRefresh = (theme: GrafanaTheme2) => {
  theme.flags = { ...theme.flags, visualDesignRefresh: true };
  return theme;
};

const renderWithTheme = (theme: GrafanaTheme2, ui: React.ReactElement) =>
  render(<ThemeContext.Provider value={theme}>{ui}</ThemeContext.Provider>);

// The theme that ThemeContext provides when a test doesn't set one.
const defaultTheme = createTheme();

// jsdom doesn't compute relative colors or apply :hover, so this reads a value from the button's own CSS rules.
const ruleStyle = (button: HTMLElement, pseudo = '') =>
  Array.from(document.styleSheets)
    .flatMap((sheet) => Array.from(sheet.cssRules))
    .find(
      (rule): rule is CSSStyleRule =>
        rule instanceof CSSStyleRule &&
        button.classList.contains(rule.selectorText.replace(/^\./, '').replace(pseudo, '')) &&
        rule.selectorText.endsWith(pseudo || button.classList[0])
    )?.style;

describe('Banner', () => {
  describe('variant', () => {
    it.each([
      { variant: 'error', role: 'alert' },
      { variant: 'warning', role: 'alert' },
      { variant: 'info', role: 'status' },
      { variant: 'success', role: 'status' },
    ] as const)('makes a $variant banner a live region with role $role, named by its title', ({ variant, role }) => {
      render(<Banner title="Quota exceeded" variant={variant} />);
      expect(screen.getByRole(role, { name: 'Quota exceeded' })).toBeInTheDocument();
    });

    it('makes a neutral banner, the default, a section landmark named by its title and not a live region', () => {
      render(<Banner title="Try the new editor" />);
      expect(screen.getByRole('region', { name: 'Try the new editor' })).toBeInTheDocument();
      expect(screen.queryByRole('status')).not.toBeInTheDocument();
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    });

    it('keeps the role passed in', () => {
      render(<Banner title="Saved" variant="error" role="status" />);
      expect(screen.getByRole('status', { name: 'Saved' })).toBeInTheDocument();
    });

    it('emits the Alert test id for a severity, so that existing e2e tests keep finding it', () => {
      render(<Banner title="Saved" variant="success" />);
      expect(screen.getByTestId(selectors.components.Alert.alertV2('success'))).toBeInTheDocument();
    });

    it('emits the Banner test id for a neutral banner', () => {
      render(<Banner title="Try the new editor" />);
      expect(screen.getByTestId(selectors.components.Banner.container)).toBeInTheDocument();
    });

    it("shows the severity's icon by default, and no icon for a neutral banner", () => {
      render(
        <>
          <Banner title="Quota exceeded" variant="warning" />
          <Banner title="Try the new editor" />
        </>
      );
      expect(screen.getByTestId('icon-exclamation-triangle')).toBeInTheDocument();
      expect(
        within(screen.getByRole('region', { name: 'Try the new editor' })).queryByTestId(/^icon-/)
      ).not.toBeInTheDocument();
    });

    // The check for the props is the @ts-expect-error, which fails type checking if Banner takes them again.
    it('has no outer margin, and takes no spacing props, which only Alert has', () => {
      render(
        <>
          <Banner title="Quota exceeded" variant="warning" />
          {/* @ts-expect-error bottomSpacing and topSpacing are Alert's props, not Banner's. */}
          <Banner title="Spaced" variant="info" bottomSpacing={2} topSpacing={1} />
        </>
      );
      expect(screen.getByRole('alert', { name: 'Quota exceeded' })).toHaveStyle({
        marginBottom: '0px',
        marginTop: '0px',
      });
    });

    it('names its dismiss X icon Close banner', () => {
      render(<Banner title="Try the new editor" icon="rocket" onRemove={jest.fn()} />);
      expect(screen.getByRole('button', { name: 'Close banner' })).toBeInTheDocument();
    });

    // The check is the @ts-expect-error, which fails type checking if Banner takes closeLabel again. At runtime a
    // closeLabel still reaches AbstractBanner, as Alert's does.
    it('takes no closeLabel, which only Alert has', () => {
      // @ts-expect-error closeLabel is Alert's, not Banner's.
      render(<Banner title="Labelled" variant="info" onRemove={jest.fn()} closeLabel="Close" />);
      expect(screen.getByRole('button', { name: 'Close' })).toBeInTheDocument();
    });

    it('shows the icon passed in', () => {
      render(<Banner title="Try the new editor" icon="rocket" />);
      expect(screen.getByTestId('icon-rocket')).toBeInTheDocument();
    });

    // The checks are the @ts-expect-error lines, which fail type checking if Banner's icon accepts a spinner again.
    it('takes loading, not a spinner icon, to show that it is loading', () => {
      render(
        <>
          {/* @ts-expect-error Banner shows loading with loading, not with a spinner icon. */}
          <Banner title="Spinner icon" icon="spinner" />
          {/* @ts-expect-error The deprecated spinner icon name is refused too. */}
          <Banner title="Deprecated spinner icon" icon="fa fa-spinner" />
          <Banner title="Loading" loading />
        </>
      );
      expect(within(screen.getByRole('region', { name: 'Loading' })).getByTestId('Spinner')).toBeInTheDocument();
    });
  });

  describe('colors', () => {
    it("uses the severity's subtle background with the visual refresh", () => {
      const theme = withRefresh(createTheme());
      renderWithTheme(theme, <Banner title="Quota exceeded" variant="warning" />);
      expect(screen.getByTestId(selectors.components.Alert.alertV2('warning'))).toHaveStyle({
        backgroundColor: theme.colors.warning.subtleBackground,
      });
    });

    it("uses the banner.prominent tokens for a prominent banner's background and text", () => {
      const theme = withRefresh(
        createTheme({
          components: { banner: { prominent: { error: { background: 'rgb(1, 2, 3)', text: 'rgb(4, 5, 6)' } } } },
        })
      );
      renderWithTheme(theme, <Banner title="Invoice overdue" variant="error" prominent />);
      expect(screen.getByTestId(selectors.components.Alert.alertV2('error'))).toHaveStyle({
        backgroundColor: 'rgb(1, 2, 3)',
      });
      expect(screen.getByText('Invoice overdue')).toHaveStyle({ color: 'rgb(4, 5, 6)' });
    });

    it('uses the banner.neutral tokens of the primary theme color by default, with the visual refresh', () => {
      const theme = withRefresh(
        createTheme({ components: { banner: { neutral: { primary: { background: 'rgb(7, 8, 9)' } } } } })
      );
      renderWithTheme(theme, <Banner title="Try the new editor" />);
      expect(screen.getByTestId(selectors.components.Banner.container)).toHaveStyle({
        backgroundColor: 'rgb(7, 8, 9)',
      });
    });

    it('uses the banner.neutral tokens of the theme color passed in, with the visual refresh', () => {
      const theme = withRefresh(
        createTheme({ components: { banner: { neutral: { accent: { text: 'rgb(10, 11, 12)' } } } } })
      );
      renderWithTheme(theme, <Banner title="Try the new editor" themeColor="accent" />);
      expect(screen.getByText('Try the new editor')).toHaveStyle({ color: 'rgb(10, 11, 12)' });
    });

    it("uses the theme color's transparent background without the visual refresh", () => {
      const theme = createTheme();
      renderWithTheme(theme, <Banner title="Try the new editor" themeColor="secondary" />);
      expect(screen.getByTestId(selectors.components.Banner.container)).toHaveStyle({
        backgroundColor: theme.colors.secondary.transparent,
      });
    });

    it('uses custom colors when all four are passed', () => {
      render(
        <Banner
          title="Try the new editor"
          backgroundColor="rgb(20, 21, 22)"
          borderColor="rgb(23, 24, 25)"
          iconColor="rgb(26, 27, 28)"
          textColor="rgb(29, 30, 31)"
        />
      );
      expect(screen.getByTestId(selectors.components.Banner.container)).toHaveStyle({
        backgroundColor: 'rgb(20, 21, 22)',
      });
      expect(screen.getByText('Try the new editor')).toHaveStyle({ color: 'rgb(29, 30, 31)' });
    });
  });

  describe('action', () => {
    it("renders a Button action as a BannerActionButton in the severity's colors", () => {
      render(
        <>
          <Banner title="Quota exceeded" variant="warning" action={<Button variant="primary">Request</Button>} />
        </>
      );
      expect(screen.getByRole('button', { name: 'Request' })).toHaveStyle({
        background: defaultTheme.colors.warning.text,
      });
    });

    it('renders a LinkButton inside a Stack as a BannerActionButton link, keeping its href', () => {
      render(
        <>
          <Banner
            title="Quota exceeded"
            variant="info"
            action={
              <Stack>
                <LinkButton href="/docs">Read docs</LinkButton>
              </Stack>
            }
          />
        </>
      );
      const link = screen.getByRole('link', { name: 'Read docs' });
      expect(link).toHaveAttribute('href', '/docs');
      expect(link).toHaveStyle({ background: defaultTheme.colors.info.text });
    });

    it('keeps a destructive Button and LinkButton destructive, at the default size and fill, beside a restyled Button', () => {
      const onDelete = jest.fn();
      render(
        <>
          <Banner
            title="Orphaned resource"
            variant="warning"
            action={
              <Stack>
                <Button variant="secondary">Convert to local</Button>
                <Button variant="destructive" size="sm" fill="outline" className="custom" onClick={onDelete}>
                  Delete
                </Button>
                <LinkButton variant="destructive" size="lg" fullWidth href="/remove">
                  Remove
                </LinkButton>
              </Stack>
            }
          />
          <Button variant="destructive">Button reference</Button>
          <LinkButton variant="destructive" href="/reference">
            Link reference
          </LinkButton>
        </>
      );

      const deleteButton = screen.getByRole('button', { name: 'Delete' });
      expect(deleteButton).toHaveClass(screen.getByRole('button', { name: 'Button reference' }).className, {
        exact: true,
      });
      deleteButton.click();
      expect(onDelete).toHaveBeenCalledTimes(1);

      const removeLink = screen.getByRole('link', { name: 'Remove' });
      expect(removeLink).toHaveAttribute('href', '/remove');
      expect(removeLink).toHaveClass(screen.getByRole('link', { name: 'Link reference' }).className, { exact: true });

      expect(screen.getByRole('button', { name: 'Convert to local' })).toHaveStyle({
        background: defaultTheme.colors.warning.text,
      });
    });

    // Tooltip needs its one child as an element, not as an array, so the restyling keeps a single child single.
    it('restyles a Button wrapped in a Tooltip, keeping the Tooltip working', async () => {
      render(
        <>
          <Banner
            title="Preview"
            variant="warning"
            action={
              <Tooltip content="You can't save this dashboard">
                <Button disabled>Save</Button>
              </Tooltip>
            }
          />
        </>
      );
      // A disabled BannerActionButton has a transparent background and the weak border, which a disabled solid Button
      // doesn't, so this shows the button was restyled.
      expect(await screen.findByRole('button', { name: 'Save' })).toHaveStyle({
        background: 'transparent',
        border: `1px solid ${defaultTheme.colors.border.weak}`,
      });
    });

    it("fills a neutral banner's Button action with the theme color's icon color", () => {
      const theme = withRefresh(
        createTheme({ components: { banner: { neutral: { tertiary: { icon: 'rgb(32, 33, 34)' } } } } })
      );
      renderWithTheme(theme, <Banner title="Try it" themeColor="tertiary" action={<Button>Try it now</Button>} />);
      expect(screen.getByRole('button', { name: 'Try it now' })).toHaveStyle({ background: 'rgb(32, 33, 34)' });
    });

    // The classic themes' banner backgrounds are translucent, so the label takes an opaque version of the background.
    // The button's own hover moves the fill away from its label, which would leave a prominent banner's white fill
    // white, so a prominent banner's action tints the fill towards the banner's background and moves the label, which
    // is that background, away from the fill. A neutral banner's action keeps the button's own hover.
    it("tints a prominent banner's action towards its background on hover, and moves the label away", () => {
      const theme = withRefresh(
        createTheme({
          components: { banner: { prominent: { error: { background: 'rgb(41, 42, 43)', text: '#ffffff' } } } },
        })
      );
      renderWithTheme(
        theme,
        <>
          <Banner title="Overdue" variant="error" prominent action={<Button>Pay now</Button>} />
          <Banner title="Try it" themeColor="tertiary" action={<Button>Try it now</Button>} />
        </>
      );
      const prominent = ruleStyle(screen.getByRole('button', { name: 'Pay now' }), ':hover');
      expect(prominent?.background).toMatch(/^color-mix\(in srgb, #ffffff, rgb\(from rgb\(41, 42, 43\) .*\) 15%\)$/);
      expect(prominent?.color).toMatch(
        /^color-mix\(in oklab, rgb\(from rgb\(41, 42, 43\) .*\), oklch\(from #ffffff calc\(1 - clamp\(0, \(l - 0\.7937\) \* 1000000, 1\)\) 0 0 \/ 1\) 25%\)$/
      );
      // A neutral banner's action moves its fill away from its banner-colored label instead.
      const neutral = ruleStyle(screen.getByRole('button', { name: 'Try it now' }), ':hover');
      expect(neutral?.background).toMatch(/^color-mix\(in oklab, \S+, oklch\(from rgb\(from .*\) 15%\)$/);
    });

    // In light themes with the visual refresh, a prominent banner's text is black, so its action takes the severity's
    // own colors instead of a black fill: a fill halfway between its text and emphasized text colors, and the pale
    // subtle background as the label. Its label isn't the banner's background, so it keeps the button's own hover.
    it("fills a refresh light prominent banner's action with its severity's colors, and keeps the button's hover", () => {
      const theme = withRefresh(createTheme({ colors: { mode: 'light' } }));
      renderWithTheme(theme, <Banner title="Overdue" variant="error" prominent action={<Button>Pay now</Button>} />);
      const button = screen.getByRole('button', { name: 'Pay now' });
      const fill = `color-mix(in oklab, ${theme.colors.error.text}, ${theme.colors.error.textEmphasis})`;
      const label = ruleStyle(button)?.color;
      expect(ruleStyle(button)?.background).toBe(fill);
      expect(label).toMatch(
        new RegExp(`^rgb\\(from ${theme.colors.error.subtleBackground.replace(/[()]/g, '\\$&')} .* / 1\\)$`)
      );
      const hover = ruleStyle(button, ':hover');
      expect(hover?.background).toBe(
        `color-mix(in oklab, ${fill}, oklch(from ${label} calc(1 - clamp(0, (l - 0.7937) * 1000000, 1)) 0 0 / 1) 15%)`
      );
      expect(hover?.color).toBe(label);
    });

    it("labels an action with the banner's background, made opaque", () => {
      render(
        <Banner
          title="Try the new editor"
          backgroundColor="rgba(50, 51, 52, 0.5)"
          borderColor="rgb(53, 54, 55)"
          iconColor="rgb(56, 57, 58)"
          textColor="rgb(59, 60, 61)"
          action={<Button>Try it now</Button>}
        />
      );
      const label = ruleStyle(screen.getByRole('button', { name: 'Try it now' }))?.color;
      expect(label).toMatch(/^rgb\(from rgba\(50, 51, 52, 0\.5\) .* \/ 1\)$/);
    });

    // A prominent banner's background is saturated, so the text dismiss button's hover darkens or lightens it instead
    // of tinting it with the label color, which would lower the label's contrast. BannerDismissButton.test.tsx checks
    // the overlay itself.
    it("gives a prominent banner's text dismiss button the saturated hover, and a neutral one's the tinted hover", () => {
      const theme = withRefresh(
        createTheme({
          components: {
            banner: {
              prominent: { error: { text: 'rgb(41, 42, 43)' } },
              neutral: { tertiary: { icon: 'rgb(44, 45, 46)' } },
            },
          },
        })
      );
      renderWithTheme(
        theme,
        <>
          <Banner title="Overdue" variant="error" prominent buttonContent="Not now" onRemove={jest.fn()} />
          <Banner title="Try it" themeColor="tertiary" buttonContent="Later" onRemove={jest.fn()} />
        </>
      );
      expect(ruleStyle(screen.getByRole('button', { name: 'Not now' }), ':hover')?.background).toBe(
        'oklch(from rgb(41, 42, 43) calc(1 - clamp(0, (l - 0.7937) * 1000000, 1)) 0 0 / 0.15)'
      );
      expect(ruleStyle(screen.getByRole('button', { name: 'Later' }), ':hover')?.background).toBe(
        'color-mix(in srgb, rgb(44, 45, 46) 15%, transparent)'
      );
    });

    it("keeps an action BannerActionButton's own color in a subtle banner, and replaces it in a prominent one", () => {
      const theme = withRefresh(
        createTheme({ components: { banner: { prominent: { error: { text: 'rgb(35, 36, 37)' } } } } })
      );
      renderWithTheme(
        theme,
        <>
          <Banner
            title="Subtle"
            variant="error"
            action={<BannerActionButton customColor="rgb(38, 39, 40)">Own color</BannerActionButton>}
          />
          <Banner
            title="Prominent"
            variant="error"
            prominent
            action={<BannerActionButton customColor="rgb(38, 39, 40)">Replaced color</BannerActionButton>}
          />
        </>
      );
      expect(screen.getByRole('button', { name: 'Own color' })).toHaveStyle({ background: 'rgb(38, 39, 40)' });
      expect(screen.getByRole('button', { name: 'Replaced color' })).toHaveStyle({ background: 'rgb(35, 36, 37)' });
    });
  });

  describe('content buttons', () => {
    it("gives a BannerActionButton in the content the banner's colors, replacing its own", () => {
      render(
        <Banner
          title="Try the new editor"
          backgroundColor="rgb(50, 51, 52)"
          borderColor="rgb(53, 54, 55)"
          iconColor="rgb(56, 57, 58)"
          textColor="rgb(59, 60, 61)"
        >
          <p>
            Read more. <BannerActionButton severity="success">Details</BannerActionButton>
          </p>
        </Banner>
      );
      expect(screen.getByRole('button', { name: 'Details' })).toHaveStyle({ background: 'rgb(56, 57, 58)' });
    });

    // Like Trans with interpolation values, this component takes children that React can't render on its own: an
    // object among strings. A real Trans isn't used here, because the i18n extractor would add its key to the locales.
    const Interpolate = ({ children }: { children: Array<string | Record<string, string>> }) => (
      <>{children.map((part) => (typeof part === 'string' ? part : Object.values(part).join(''))).join('')}</>
    );

    it('renders content whose children include interpolation objects, as Trans takes', () => {
      render(
        <Banner title="Behind branch" variant="info">
          <Interpolate>View it in {{ repoType: 'GitHub' }} to see the latest changes.</Interpolate>
        </Banner>
      );
      expect(screen.getByText('View it in GitHub to see the latest changes.')).toBeInTheDocument();
    });

    it('leaves a Button in the content unchanged', () => {
      render(
        <>
          <Banner title="Quota exceeded" variant="warning">
            <Button variant="primary">In content</Button>
          </Banner>
          <Button variant="primary">Reference</Button>
        </>
      );
      expect(screen.getByRole('button', { name: 'In content' })).toHaveClass(
        screen.getByRole('button', { name: 'Reference' }).className
      );
    });
  });
});
