import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { createTheme, ThemeContext } from '@grafana/data';

import { Button } from '../Button/Button';

import { AbstractBanner, type AbstractBannerProps } from './AbstractBanner';
import { getOpaqueBackgroundColor } from './AbstractBanner.styles';
import { BannerDismissButton } from './BannerDismissButton';

const defaultProps: Pick<
  AbstractBannerProps,
  'role' | 'icon' | 'backgroundColor' | 'borderColor' | 'iconColor' | 'textColor'
> = {
  role: 'alert',
  icon: 'exclamation-circle',
  backgroundColor: 'rgba(209, 14, 92, 0.15)',
  borderColor: 'rgba(209, 14, 92, 0.25)',
  iconColor: '#d10e5c',
  textColor: '#222426',
};

describe('AbstractBanner', () => {
  it('sets the accessible label correctly based on the title if there is no aria-label set', () => {
    render(<AbstractBanner {...defaultProps} title="Uh oh spagghettios!" />);
    expect(screen.getByRole('alert', { name: 'Uh oh spagghettios!' })).toBeInTheDocument();
  });

  it('prefers the aria-label attribute over the title if it is set', () => {
    render(<AbstractBanner {...defaultProps} title="Uh oh spagghettios!" aria-label="A fancy label" />);
    expect(screen.queryByRole('alert', { name: 'Uh oh spagghettios!' })).not.toBeInTheDocument();
    expect(screen.getByRole('alert', { name: 'A fancy label' })).toBeInTheDocument();
  });

  it('applies the role it is given', () => {
    render(<AbstractBanner {...defaultProps} title="Info message" role="status" />);
    expect(screen.getByRole('status', { name: 'Info message' })).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('uses 8px 16px padding by default and 4px 12px when compact is set', () => {
    const { rerender } = render(<AbstractBanner {...defaultProps} title="Test" dataTestId="container" />);
    expect(screen.getByTestId('container')).toHaveStyle({ padding: '8px 16px' });

    rerender(<AbstractBanner {...defaultProps} title="Test" dataTestId="container" compact />);
    expect(screen.getByTestId('container')).toHaveStyle({ padding: '4px 12px' });
  });

  it('applies dataTestId to the inner container and keeps a passed-through data-testid on the outer element', () => {
    render(<AbstractBanner {...defaultProps} title="Test" dataTestId="inner-id" data-testid="outer-id" />);
    const outer = screen.getByRole('alert');
    expect(screen.getByTestId('outer-id')).toBe(outer);
    expect(screen.getByTestId('inner-id')).not.toBe(outer);
    expect(outer).toContainElement(screen.getByTestId('inner-id'));
  });

  it('replaces the icon with a loading spinner when loading is set', () => {
    render(<AbstractBanner {...defaultProps} title="Loading data" loading />);
    expect(screen.getByRole('alert')).toContainElement(screen.getByTestId('Spinner'));
    expect(screen.getByLabelText('Loading')).toBeInTheDocument();
  });

  it('keeps the dismiss X icon while loading, so the banner can still be dismissed', async () => {
    const onRemove = jest.fn();
    render(<AbstractBanner {...defaultProps} title="Loading data" loading onRemove={onRemove} />);
    await userEvent.click(screen.getByRole('button', { name: /close banner/i }));
    expect(onRemove).toHaveBeenCalledTimes(1);
  });

  it('keeps the buttonContent dismiss button while loading, so the banner can still be dismissed', async () => {
    const onRemove = jest.fn();
    render(
      <AbstractBanner {...defaultProps} title="Loading data" loading onRemove={onRemove} buttonContent="Not now" />
    );
    await userEvent.click(screen.getByRole('button', { name: 'Not now' }));
    expect(onRemove).toHaveBeenCalledTimes(1);
  });

  describe('without a role', () => {
    const { role, ...propsWithoutRole } = defaultProps;

    it('is a section landmark named by its title, and not a live region', () => {
      render(<AbstractBanner {...propsWithoutRole} title="Try the new editor" />);
      expect(screen.getByRole('region', { name: 'Try the new editor' })).toBeInTheDocument();
      expect(screen.queryByRole('status')).not.toBeInTheDocument();
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    });

    it('names the section with aria-label when it is set', () => {
      render(<AbstractBanner {...propsWithoutRole} title="Try the new editor" aria-label="New editor" />);
      expect(screen.getByRole('region', { name: 'New editor' })).toBeInTheDocument();
    });

    it('is a section landmark named by aria-label without a title', () => {
      render(<AbstractBanner {...propsWithoutRole} aria-label="Announcement" />);
      expect(screen.getByRole('region', { name: 'Announcement' })).toBeInTheDocument();
    });

    it('is not a landmark without a title or an aria-label', () => {
      render(<AbstractBanner {...propsWithoutRole}>Grafana 13 is out.</AbstractBanner>);
      expect(screen.queryByRole('region')).not.toBeInTheDocument();
      expect(screen.getByText('Grafana 13 is out.')).toBeInTheDocument();
    });
  });

  it('removes the bottom margin of the last paragraph in the content, at any depth', () => {
    render(
      <AbstractBanner {...defaultProps}>
        <div>
          <p>First paragraph</p>
          <p>Last paragraph</p>
        </div>
      </AbstractBanner>
    );

    // Stands in for the global styles, which give every paragraph a bottom margin. jsdom ignores specificity and applies
    // matching rules in the order its style sheets were created, so the rule goes first in the sheet that holds the
    // banner's styles, where it loses to them as it does by specificity in a browser.
    const contentClass = screen.getByText('Last paragraph').parentElement?.parentElement?.className;
    const bannerSheet = Array.from(document.styleSheets).find((sheet) =>
      Array.from(sheet.cssRules).some(
        (rule) => rule instanceof CSSStyleRule && rule.selectorText === `.${contentClass}`
      )
    );
    bannerSheet?.insertRule('p { margin-bottom: 16px; }', 0);

    expect(screen.getByText('First paragraph')).toHaveStyle({ marginBottom: '16px' });
    expect(screen.getByText('Last paragraph')).toHaveStyle({ marginBottom: '0px' });

    bannerSheet?.deleteRule(0);
  });

  describe.each([
    ['without a title', undefined],
    ['with an empty title', ''],
  ])('%s', (_, title) => {
    it('renders the content first, with no title element before it', () => {
      render(
        <AbstractBanner {...defaultProps} title={title}>
          Grafana 13 is out.
        </AbstractBanner>
      );
      const content = screen.getByText('Grafana 13 is out.');
      expect(content.parentElement?.firstElementChild).toBe(content);
    });

    it('gives a live region no accessible name', () => {
      render(
        <AbstractBanner {...defaultProps} title={title}>
          Grafana 13 is out.
        </AbstractBanner>
      );
      expect(screen.getByRole('alert')).not.toHaveAttribute('aria-label');
    });
  });

  it('renders no spinner by default', () => {
    render(<AbstractBanner {...defaultProps} title="Test" />);
    expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
  });

  it('renders no icon tile without an icon', () => {
    const { icon, ...propsWithoutIcon } = defaultProps;
    render(<AbstractBanner {...propsWithoutIcon} title="Test" />);
    expect(screen.queryByTestId('icon-exclamation-circle')).not.toBeInTheDocument();
    // The inner container's first child is the title block, not an empty icon tile.
    expect(screen.getByRole('alert').firstElementChild?.firstElementChild).toHaveTextContent('Test');
  });

  it('shows the spinner without an icon while loading', () => {
    const { icon, ...propsWithoutIcon } = defaultProps;
    render(<AbstractBanner {...propsWithoutIcon} title="Test" loading />);
    expect(screen.getByTestId('Spinner')).toBeInTheDocument();
  });

  describe('action prop', () => {
    it('renders the provided action element', () => {
      render(
        <AbstractBanner
          {...defaultProps}
          title="Quota exceeded"
          action={<Button onClick={jest.fn()}>Request increase</Button>}
        />
      );
      expect(screen.getByRole('button', { name: 'Request increase' })).toBeInTheDocument();
    });

    it('renders both action element and dismiss button when onRemove is also set', () => {
      render(
        <AbstractBanner
          {...defaultProps}
          title="Quota exceeded"
          action={<Button onClick={jest.fn()}>Request increase</Button>}
          onRemove={jest.fn()}
        />
      );
      expect(screen.getByRole('button', { name: 'Request increase' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /close banner/i })).toBeInTheDocument();
    });

    it('calls the action handler when clicked', async () => {
      const user = userEvent.setup();
      const onAction = jest.fn();
      render(<AbstractBanner {...defaultProps} title="Test" action={<Button onClick={onAction}>Do action</Button>} />);
      await user.click(screen.getByRole('button', { name: 'Do action' }));
      expect(onAction).toHaveBeenCalledTimes(1);
    });
  });

  describe('button accessible names and onRemove', () => {
    it('uses visible string buttonContent as the accessible name', () => {
      render(<AbstractBanner {...defaultProps} title="Test" buttonContent="Go back" onRemove={jest.fn()} />);
      expect(screen.getByRole('button', { name: 'Go back' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /close banner/i })).not.toBeInTheDocument();
    });

    it('uses visible element buttonContent as the accessible name', () => {
      render(
        <AbstractBanner {...defaultProps} title="Test" buttonContent={<span>Go back</span>} onRemove={jest.fn()} />
      );
      expect(screen.getByRole('button', { name: 'Go back' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /close banner/i })).not.toBeInTheDocument();
    });

    it('wraps buttonContent that is not a Button in a button that calls onRemove', async () => {
      const user = userEvent.setup();
      const onRemove = jest.fn();
      render(
        <AbstractBanner {...defaultProps} title="Test" onRemove={onRemove} buttonContent={<span>Dismiss</span>} />
      );
      await user.click(screen.getByRole('button', { name: 'Dismiss' }));
      expect(onRemove).toHaveBeenCalledTimes(1);
    });

    it('colors the wrapping button with dismissButtonBackgroundColor and dismissButtonTextColor', () => {
      render(
        <AbstractBanner
          {...defaultProps}
          title="Test"
          dismissButtonBackgroundColor="rgb(61, 113, 217)"
          dismissButtonTextColor="rgb(255, 255, 255)"
          onRemove={jest.fn()}
          buttonContent={<span>Dismiss</span>}
        />
      );
      expect(screen.getByRole('button', { name: 'Dismiss' })).toHaveStyle({
        backgroundColor: 'rgb(61, 113, 217)',
        color: 'rgb(255, 255, 255)',
      });
    });

    // With the visual refresh flag on, themes other than the refresh themes still have translucent subtle backgrounds.
    it('uses an opaque version of a translucent backgroundColor for the wrapping button text with the visual refresh', () => {
      const theme = createTheme();
      theme.flags = { ...theme.flags, visualDesignRefresh: true };
      render(
        <ThemeContext.Provider value={theme}>
          <AbstractBanner {...defaultProps} title="Test" onRemove={jest.fn()} buttonContent={<span>Dismiss</span>} />
          <BannerDismissButton
            backgroundColor={defaultProps.iconColor}
            textColor={getOpaqueBackgroundColor(theme, defaultProps.backgroundColor)}
          >
            Reference
          </BannerDismissButton>
        </ThemeContext.Provider>
      );
      expect(screen.getByRole('button', { name: 'Dismiss' })).toHaveClass(
        screen.getByRole('button', { name: 'Reference' }).className
      );
    });

    it('uses an opaque version of backgroundColor for the wrapping button text by default in the other themes', () => {
      const theme = createTheme();
      render(
        <ThemeContext.Provider value={theme}>
          <AbstractBanner {...defaultProps} title="Test" onRemove={jest.fn()} buttonContent={<span>Dismiss</span>} />
          <BannerDismissButton
            backgroundColor={defaultProps.iconColor}
            textColor={getOpaqueBackgroundColor(theme, defaultProps.backgroundColor)}
          >
            Reference
          </BannerDismissButton>
        </ThemeContext.Provider>
      );
      expect(screen.getByRole('button', { name: 'Dismiss' })).toHaveClass(
        screen.getByRole('button', { name: 'Reference' }).className
      );
    });

    it('renders dismiss X icon when only onRemove is set and announces as Close banner', () => {
      render(<AbstractBanner {...defaultProps} title="Test" onRemove={jest.fn()} />);
      expect(screen.getByRole('button', { name: 'Close banner' })).toBeInTheDocument();
    });

    it('names the dismiss X icon with closeLabel when it is set', () => {
      render(<AbstractBanner {...defaultProps} title="Test" onRemove={jest.fn()} closeLabel="Close alert" />);
      expect(screen.getByRole('button', { name: 'Close alert' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Close banner' })).not.toBeInTheDocument();
    });

    it('calls onRemove when the dismiss X icon is clicked', async () => {
      const user = userEvent.setup();
      const onRemove = jest.fn();
      render(<AbstractBanner {...defaultProps} title="Test" onRemove={onRemove} />);
      await user.click(screen.getByRole('button', { name: 'Close banner' }));
      expect(onRemove).toHaveBeenCalledTimes(1);
    });
  });
});
