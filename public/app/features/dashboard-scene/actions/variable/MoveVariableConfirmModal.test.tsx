import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { MoveVariableConfirmModal } from './MoveVariableConfirmModal';

describe('MoveVariableConfirmModal', () => {
  it('lists each warning separately and moves on confirm', async () => {
    const onConfirm = jest.fn();
    const onDismiss = jest.fn();
    render(
      <MoveVariableConfirmModal
        name="env"
        target="Row A"
        warnings={['First warning', 'Second warning']}
        onConfirm={onConfirm}
        onDismiss={onDismiss}
      />
    );

    expect(screen.getByText('Move $env to Row A?')).toBeInTheDocument();
    expect(screen.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'First warning',
      'Second warning',
    ]);

    await userEvent.click(screen.getByRole('button', { name: 'Move' }));
    expect(onConfirm).toHaveBeenCalledTimes(1);
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });
});
