import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { createTheme } from '@grafana/data';

import { SegmentInput } from './SegmentInput';

const theme = createTheme();

describe('SegmentInput', () => {
  it('passes the typed text to onChange and closes the input when it loses focus', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    render(<SegmentInput value="10" onChange={onChange} />);

    await user.click(screen.getByRole('button', { name: '10' }));
    await user.clear(screen.getByRole('textbox'));
    await user.type(screen.getByRole('textbox'), '20');
    await user.tab();

    expect(onChange).toHaveBeenLastCalledWith('20');
    expect(screen.getByRole('button', { name: '10' })).toBeInTheDocument();
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument();
  });

  it('fills its row and has the primary border color while it is edited', () => {
    render(<SegmentInput autofocus value="10" onChange={jest.fn()} />);

    expect(screen.getByRole('textbox')).toHaveFocus();
    expect(screen.getByRole('textbox')).toHaveStyle({
      width: '100%',
      borderColor: theme.colors.primary.border,
    });
  });

  it('has the secondary text color in a hidden query', () => {
    render(
      <div className="query-editor-row--disabled">
        <SegmentInput autofocus value="10" onChange={jest.fn()} />
      </div>
    );

    expect(screen.getByRole('textbox')).toHaveStyle({ color: theme.colors.text.secondary });
  });
});
