import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { LogFieldsHeader, type LogFieldsHeaderProps } from './LogFieldsHeader';

function setup(overrides: Partial<LogFieldsHeaderProps> = {}) {
  const props: LogFieldsHeaderProps = {
    allCount: 26,
    displayedCount: 2,
    onCollapse: jest.fn(),
    onSearchChange: jest.fn(),
    onViewChange: jest.fn(),
    searchValue: '',
    view: 'all',
    ...overrides,
  };
  render(<LogFieldsHeader {...props} />);
  return props;
}

describe('LogFieldsHeader', () => {
  it('shows the field counts and marks the active view', () => {
    setup({ view: 'displayed' });

    expect(screen.getByRole('button', { name: 'All 26' })).toHaveAttribute('aria-pressed', 'false');
    expect(screen.getByRole('button', { name: 'Displayed 2' })).toHaveAttribute('aria-pressed', 'true');
  });

  it('reports the selected view', async () => {
    const props = setup();

    await userEvent.click(screen.getByRole('button', { name: 'Displayed 2' }));

    expect(props.onViewChange).toHaveBeenCalledWith('displayed');
  });

  it('reports search changes', async () => {
    const props = setup();

    await userEvent.type(screen.getByPlaceholderText('Search field names and values'), 'a');
    expect(props.onSearchChange).toHaveBeenCalledWith('a');
  });

  it('clears a non-empty search', async () => {
    const props = setup({ searchValue: 'level' });

    await userEvent.click(screen.getByRole('button', { name: 'Clear' }));

    expect(props.onSearchChange).toHaveBeenCalledWith('');
  });

  it('reports collapse', async () => {
    const props = setup();

    await userEvent.click(screen.getByRole('button', { name: 'Collapse sidebar' }));

    expect(props.onCollapse).toHaveBeenCalledTimes(1);
  });
});
