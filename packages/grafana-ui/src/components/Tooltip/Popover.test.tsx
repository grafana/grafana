import { fireEvent, render, screen } from '@testing-library/react';

import { Popover } from './Popover';

it.each([undefined, false])('preserves a noninteractive wrapper when dismissOnScroll=%s', (dismissOnScroll) => {
  const reference = document.createElement('button');
  document.body.appendChild(reference);
  const onDismiss = jest.fn();
  const { unmount } = render(
    <Popover
      show
      referenceElement={reference}
      content="Group by options"
      data-testid="popover"
      dismissOnScroll={dismissOnScroll}
      onDismiss={onDismiss}
    />
  );
  const popup = screen.getByTestId('popover');
  expect(popup).toHaveTextContent('Group by options');
  expect(popup).not.toHaveAttribute('tabindex');
  expect(popup).not.toHaveAttribute('data-floating-ui-focusable');
  fireEvent.scroll(window);
  expect(onDismiss).not.toHaveBeenCalled();
  unmount();
  reference.remove();
});

it('dismisses an opted-in popover on ancestor scroll without dismissing on internal scroll', () => {
  const reference = document.createElement('button');
  document.body.appendChild(reference);
  const onDismiss = jest.fn();
  const { unmount } = render(
    <Popover
      show
      referenceElement={reference}
      content="Filter options"
      data-testid="popover"
      dismissOnScroll
      onDismiss={onDismiss}
    />
  );
  expect(screen.getByTestId('popover')).toHaveTextContent('Filter options');
  fireEvent.scroll(screen.getByTestId('popover'));
  expect(onDismiss).not.toHaveBeenCalled();
  fireEvent.scroll(window);
  expect(onDismiss).toHaveBeenCalledTimes(1);
  unmount();
  reference.remove();
});
