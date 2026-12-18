import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { Button } from '../Button/Button';
import { IconButton } from '../IconButton/IconButton';

import { Card } from './Card';

describe('Card', () => {
  it('should execute callback when clicked', async () => {
    const user = userEvent.setup();
    const callback = jest.fn();
    render(
      <Card noMargin onClick={callback}>
        <Card.Heading>Test Heading</Card.Heading>
      </Card>
    );
    await user.click(screen.getByText('Test Heading'));
    expect(callback).toHaveBeenCalledTimes(1);
  });

  it('should render data-testid on the clickable heading element', () => {
    const callback = jest.fn();
    render(
      <Card noMargin onClick={callback}>
        <Card.Heading data-testid="my-card">Test Heading</Card.Heading>
      </Card>
    );

    const heading = screen.getByTestId('my-card');
    expect(heading).toBe(screen.getByRole('button', { name: 'Test Heading' }));
    expect(screen.getByTestId('data-testid Card heading')).toBeInTheDocument();

    heading.click();
    expect(callback).toHaveBeenCalledTimes(1);
  });

  it.each([
    { role: 'button', props: { onClick: jest.fn() } },
    { role: 'link', props: { href: '/somewhere' } },
  ])('describes the heading $role with the card description', ({ role, props }) => {
    render(
      <Card noMargin {...props}>
        <Card.Heading>Test Heading</Card.Heading>
        <Card.Description>Test description</Card.Description>
      </Card>
    );

    expect(screen.getByRole(role, { name: 'Test Heading' })).toHaveAccessibleDescription('Test description');
  });

  it('does not set aria-describedby on the heading when the card has no description', () => {
    render(
      <Card noMargin onClick={jest.fn()}>
        <Card.Heading>Test Heading</Card.Heading>
      </Card>
    );

    expect(screen.getByRole('button', { name: 'Test Heading' })).not.toHaveAttribute('aria-describedby');
  });

  it('prefers an aria-describedby passed to the heading over the card description', () => {
    render(
      <>
        <span id="custom-description">Custom description</span>
        <Card noMargin onClick={jest.fn()}>
          <Card.Heading aria-describedby="custom-description">Test Heading</Card.Heading>
          <Card.Description>Test description</Card.Description>
        </Card>
      </>
    );

    expect(screen.getByRole('button', { name: 'Test Heading' })).toHaveAccessibleDescription('Custom description');
  });

  it('renders no heading element unless the heading sets "element"', () => {
    render(
      <Card noMargin href="#details">
        <Card.Heading>Title</Card.Heading>
      </Card>
    );
    expect(screen.queryByRole('heading')).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Title' })).toBeInTheDocument();
  });

  it.each([
    { name: 'link', props: { href: '#details' } },
    { name: 'button', props: { onClick: jest.fn() } },
  ])('wraps the $name in a heading element when the heading sets "element"', ({ name, props }) => {
    render(
      <Card noMargin {...props}>
        <Card.Heading element="h3">Title</Card.Heading>
      </Card>
    );
    const heading = screen.getByRole('heading', { level: 3, name: 'Title' });
    expect(heading).toContainElement(screen.getByRole(name, { name: 'Title' }));
  });

  it('wraps the title of a static card in a heading element', () => {
    render(
      <Card noMargin>
        <Card.Heading element="h3">Title</Card.Heading>
      </Card>
    );
    const heading = screen.getByRole('heading', { level: 3, name: 'Title' });
    expect(heading).toHaveTextContent('Title');
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('keeps the radio of a selectable card inside the heading element', () => {
    render(
      <Card noMargin isSelected={false} onClick={jest.fn()}>
        <Card.Heading element="h3">Title</Card.Heading>
      </Card>
    );
    const heading = screen.getByRole('heading', { level: 3, name: 'Title' });
    expect(heading).toContainElement(screen.getByRole('button', { name: 'Title' }));
    expect(heading).toContainElement(screen.getByRole('radio', { name: 'Title' }));
  });

  it('skips the heading link while the card is disabled', async () => {
    const user = userEvent.setup();
    const onClick = jest.fn();
    const card = (disabled: boolean) => (
      <>
        <Card href="#details" onClick={onClick} disabled={disabled}>
          <Card.Heading>Details</Card.Heading>
        </Card>
        <button>Next</button>
      </>
    );
    const { rerender } = render(card(true));

    await user.tab();
    expect(screen.getByRole('button', { name: 'Next' })).toHaveFocus();
    const disabledLink = screen.getByRole('link', { name: 'Details' });
    expect(disabledLink).toHaveAttribute('aria-disabled', 'true');
    expect(disabledLink).not.toHaveAttribute('href');

    rerender(card(false));
    await user.tab({ shift: true });
    const link = screen.getByRole('link', { name: 'Details' });
    expect(link).toHaveFocus();
    expect(link).toHaveAttribute('href', '#details');
    await user.keyboard('{Enter}');
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it('exposes a disabled, named link for a standalone icon-only heading without a tab stop', async () => {
    const user = userEvent.setup();
    render(
      <>
        <Card href="#cluster" disabled>
          <Card.Heading aria-label="Production cluster">
            <span aria-hidden="true">★</span>
          </Card.Heading>
        </Card>
        <button>Next</button>
      </>
    );

    const link = screen.getByRole('link', { name: 'Production cluster' });
    expect(link).toHaveAttribute('aria-disabled', 'true');
    expect(link).not.toHaveAttribute('href');

    await user.tab();
    expect(screen.getByRole('button', { name: 'Next' })).toHaveFocus();
  });

  it.each([
    { heading: 'icon-only', hasIcon: true },
    { heading: 'empty', hasIcon: false },
  ])('preserves the radio name when a disabled link has an $heading heading', ({ hasIcon }) => {
    render(
      <Card href="#cluster" disabled isSelected>
        <Card.Heading aria-label="Production cluster">
          {hasIcon ? <span aria-hidden="true">★</span> : undefined}
        </Card.Heading>
      </Card>
    );

    expect(screen.getByRole('radio')).toHaveAccessibleName('Production cluster');
  });

  it('keeps visible heading text once and names the radio from aria-label when a disabled link is selectable', () => {
    render(
      <Card href="#prod" disabled isSelected>
        <Card.Heading aria-label="Open prod">Prod</Card.Heading>
      </Card>
    );

    expect(screen.getAllByText(/prod/i)).toHaveLength(1);
    expect(screen.getByText('Prod')).toBeVisible();
    expect(screen.getByRole('link', { name: 'Open prod' })).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByRole('radio')).toHaveAccessibleName('Open prod');
  });

  describe('Card Actions', () => {
    it('Children should be disabled or enabled according to Card disabled prop', () => {
      const { rerender } = render(
        <Card noMargin>
          <Card.Heading>Test Heading</Card.Heading>
          <Card.Actions>
            <Button>Click Me</Button>
          </Card.Actions>
          <Card.SecondaryActions>
            <IconButton name="trash-alt" aria-label="Delete" tooltip="Delete" />
          </Card.SecondaryActions>
        </Card>
      );

      expect(screen.getByRole('button', { name: 'Click Me' })).toBeEnabled();
      expect(screen.getByRole('button', { name: 'Delete' })).toBeEnabled();

      rerender(
        <Card noMargin disabled>
          <Card.Heading>Test Heading</Card.Heading>
          <Card.Actions>
            <Button>Click Me</Button>
          </Card.Actions>
          <Card.SecondaryActions>
            <IconButton name="trash-alt" aria-label="Delete" tooltip="Delete" />
          </Card.SecondaryActions>
        </Card>
      );

      expect(screen.getByRole('button', { name: 'Click Me' })).toBeDisabled();
      expect(screen.getByRole('button', { name: 'Delete' })).toBeDisabled();
    });

    it('Children should be independently enabled or disabled if explicitly set', () => {
      const { rerender } = render(
        <Card noMargin>
          <Card.Heading>Test Heading</Card.Heading>
          <Card.Actions>
            <Button disabled>Click Me</Button>
          </Card.Actions>
          <Card.SecondaryActions>
            <IconButton name="trash-alt" aria-label="Delete" tooltip="Delete" disabled />
          </Card.SecondaryActions>
        </Card>
      );

      expect(screen.getByRole('button', { name: 'Click Me' })).toBeDisabled();
      expect(screen.getByRole('button', { name: 'Delete' })).toBeDisabled();

      rerender(
        <Card noMargin disabled>
          <Card.Heading>Test Heading</Card.Heading>
          <Card.Actions>
            <Button disabled={false}>Click Me</Button>
          </Card.Actions>
          <Card.SecondaryActions>
            <IconButton name="trash-alt" aria-label="Delete" tooltip="Delete" disabled={false} />
          </Card.SecondaryActions>
        </Card>
      );

      expect(screen.getByRole('button', { name: 'Click Me' })).toBeEnabled();
      expect(screen.getByRole('button', { name: 'Delete' })).toBeEnabled();
    });

    it('Children should be conditional', () => {
      const shouldNotRender = false;
      render(
        <Card noMargin>
          <Card.Heading>Test Heading</Card.Heading>
          <Card.Actions>
            <Button>Click Me</Button>
            {shouldNotRender && <Button>Delete</Button>}
          </Card.Actions>
          <Card.SecondaryActions>
            {shouldNotRender && <IconButton name="trash-alt" aria-label="Delete" tooltip="Delete" disabled={false} />}
          </Card.SecondaryActions>
        </Card>
      );

      expect(screen.getByRole('button', { name: 'Click Me' })).toBeEnabled();
      expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
    });

    it('Should allow selectable cards', () => {
      const { rerender } = render(
        <Card noMargin isSelected={true}>
          <Card.Heading>My Option</Card.Heading>
        </Card>
      );

      expect(screen.getByRole('radio', { name: 'My Option' })).toBeInTheDocument();
      expect(screen.getByRole('radio', { name: 'My Option' })).toBeChecked();

      rerender(
        <Card noMargin isSelected={false}>
          <Card.Heading>My Option</Card.Heading>
        </Card>
      );

      expect(screen.getByRole('radio', { name: 'My Option' })).toBeInTheDocument();
      expect(screen.getByRole('radio', { name: 'My Option' })).not.toBeChecked();

      rerender(
        <Card noMargin>
          <Card.Heading>My Option</Card.Heading>
        </Card>
      );

      expect(screen.queryByRole('radio')).not.toBeInTheDocument();
    });

    it('Should fall back to a generic name for selectable cards without heading content', () => {
      render(<Card noMargin isSelected={false} />);

      expect(screen.getByRole('radio', { name: 'option' })).toBeInTheDocument();
    });
  });
});
