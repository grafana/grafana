import { css } from '@emotion/css';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { Button } from '../Button/Button';

import { Alert } from './Alert';

describe('Alert', () => {
  describe('spacing', () => {
    it('puts 16px below the alert and none above it by default', () => {
      render(<Alert title="Quota exceeded" />);
      expect(screen.getByRole('alert')).toHaveStyle({ marginBottom: '16px', marginTop: '0px' });
    });

    it('takes bottomSpacing and topSpacing in theme spacing units', () => {
      render(<Alert title="Quota exceeded" bottomSpacing={0} topSpacing={3} />);
      expect(screen.getByRole('alert')).toHaveStyle({ marginBottom: '0px', marginTop: '24px' });
    });

    // The spacing and className are on the same element, as before Alert rendered a Banner, so a className can
    // override the spacing.
    it('lets a className override the default spacing', () => {
      render(<Alert title="Quota exceeded" className={css({ marginBottom: 0 })} />);
      expect(screen.getByRole('alert')).toHaveStyle({ marginBottom: '0px' });
    });
  });

  it('sets the accessible label correctly based on the title if there is no aria-label set', () => {
    render(<Alert title="Uh oh spagghettios!" />);
    expect(screen.getByRole('alert', { name: 'Uh oh spagghettios!' })).toBeInTheDocument();
  });

  // The check is the @ts-expect-error, which fails type checking if Alert's title becomes optional like Banner's.
  it('requires a title, unlike Banner', () => {
    // @ts-expect-error Alert keeps the required title of its original API.
    render(<Alert>Content only</Alert>);
    expect(screen.getByRole('alert')).toHaveTextContent('Content only');
  });

  it('prefers the aria-label attribute over the title if it is set', () => {
    render(<Alert title="Uh oh spagghettios!" aria-label="A fancy label" />);
    expect(screen.queryByRole('alert', { name: 'Uh oh spagghettios!' })).not.toBeInTheDocument();
    expect(screen.getByRole('alert', { name: 'A fancy label' })).toBeInTheDocument();
  });

  it('infers the role based on the severity in case it is not set manually', () => {
    render(<Alert title="Error message" severity="error" />);
    expect(screen.getByRole('alert', { name: 'Error message' })).toBeInTheDocument();

    render(<Alert title="Warning message" severity="warning" />);
    expect(screen.getByRole('alert', { name: 'Warning message' })).toBeInTheDocument();

    render(<Alert title="Success message" severity="success" />);
    expect(screen.getByRole('status', { name: 'Success message' })).toBeInTheDocument();

    render(<Alert title="Info message" severity="info" />);
    expect(screen.getByRole('status', { name: 'Info message' })).toBeInTheDocument();
  });

  it('is possible to set the role manually', () => {
    render(<Alert title="Error message" severity="error" role="status" />);
    expect(screen.queryByRole('alert', { name: 'Error message' })).not.toBeInTheDocument();
    expect(screen.getByRole('status', { name: 'Error message' })).toBeInTheDocument();
  });

  describe('action prop', () => {
    it('renders the provided action element', () => {
      render(
        <Alert
          title="Quota exceeded"
          severity="warning"
          action={<Button onClick={jest.fn()}>Request increase</Button>}
        />
      );
      expect(screen.getByRole('button', { name: 'Request increase' })).toBeInTheDocument();
    });

    it('renders both action element and dismiss button when onRemove is also set', () => {
      render(
        <Alert
          title="Quota exceeded"
          severity="warning"
          action={<Button onClick={jest.fn()}>Request increase</Button>}
          onRemove={jest.fn()}
        />
      );
      expect(screen.getByRole('button', { name: 'Request increase' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /close alert/i })).toBeInTheDocument();
    });

    it('calls the action handler when clicked', async () => {
      const user = userEvent.setup();
      const onAction = jest.fn();
      render(<Alert title="Test" severity="info" action={<Button onClick={onAction}>Do action</Button>} />);
      await user.click(screen.getByRole('button', { name: 'Do action' }));
      expect(onAction).toHaveBeenCalledTimes(1);
    });
  });

  describe('button accessible names and onRemove', () => {
    it('uses visible string buttonContent as the accessible name', () => {
      render(<Alert title="Test" buttonContent="Go back" onRemove={jest.fn()} />);
      expect(screen.getByRole('button', { name: 'Go back' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /close alert/i })).not.toBeInTheDocument();
    });

    it('uses visible element buttonContent as the accessible name', () => {
      render(<Alert title="Test" buttonContent={<span>Go back</span>} onRemove={jest.fn()} />);
      expect(screen.getByRole('button', { name: 'Go back' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /close alert/i })).not.toBeInTheDocument();
    });

    it('renders dismiss X icon when only onRemove is set and announces as Close alert, unlike Banner', () => {
      render(<Alert title="Test" onRemove={jest.fn()} />);
      expect(screen.getByRole('button', { name: 'Close alert' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Close banner' })).not.toBeInTheDocument();
    });
  });
});
