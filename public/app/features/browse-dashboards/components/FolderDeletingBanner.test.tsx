import { render, screen } from 'test/test-utils';

import { FolderDeletingBanner, getCascadeDeletePercentage } from './FolderDeletingBanner';

describe('getCascadeDeletePercentage', () => {
  it.each([
    [50, 30, 40],
    [10, 0, 100],
    [10, 10, 0],
    // Remaining is recomputed on each reconcile, so it can be out of range or missing
    [10, 12, 0],
    [10, -1, 100],
    [10, undefined, 0],
    // No division by zero
    [0, 0, 0],
    [undefined, undefined, 0],
  ])('total %s remaining %s gives %s%%', (total, remaining, expected) => {
    expect(getCascadeDeletePercentage(total, remaining)).toBe(expected);
  });
});

describe('FolderDeletingBanner', () => {
  it('shows when the deletion started, the progress and the errors', () => {
    render(
      <FolderDeletingBanner
        folder={{
          cascadeDelete: {
            state: 'Failed',
            started: Date.UTC(2026, 0, 2, 3, 4, 5),
            total: 50,
            remaining: 30,
            errors: ['could not delete dashboard a', 'could not delete dashboard b'],
          },
        }}
      />
    );

    expect(screen.getByText('This folder is being deleted')).toBeInTheDocument();
    expect(screen.getByText(/Deletion started at/)).toBeInTheDocument();
    expect(screen.getByText('40% done: 30 of 50 items directly inside this folder remain.')).toBeInTheDocument();
    expect(screen.getByText('could not delete dashboard a')).toBeInTheDocument();
    expect(screen.getByText('could not delete dashboard b')).toBeInTheDocument();
  });

  it('shows only the title before the cascade has reported anything', () => {
    render(<FolderDeletingBanner folder={{}} />);

    expect(screen.getByText('This folder is being deleted')).toBeInTheDocument();
    expect(screen.queryByText(/Deletion started/)).not.toBeInTheDocument();
    expect(screen.queryByText(/% done/)).not.toBeInTheDocument();
    expect(screen.queryByText('Errors so far:')).not.toBeInTheDocument();
  });

  it('hides the progress for a zero total instead of dividing by zero', () => {
    render(<FolderDeletingBanner folder={{ cascadeDelete: { state: 'Pending', total: 0, remaining: 0 } }} />);

    expect(screen.getByText('This folder is being deleted')).toBeInTheDocument();
    expect(screen.queryByText(/% done/)).not.toBeInTheDocument();
  });

  it('hides the progress when the remaining count is missing', () => {
    render(<FolderDeletingBanner folder={{ cascadeDelete: { state: 'Pending', total: 5 } }} />);

    expect(screen.getByText('This folder is being deleted')).toBeInTheDocument();
    expect(screen.queryByText(/% done/)).not.toBeInTheDocument();
  });
});
