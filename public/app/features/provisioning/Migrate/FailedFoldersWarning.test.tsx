import { render, screen, within } from 'test/test-utils';

import { FailedFoldersWarning } from './FailedFoldersWarning';

const folder = (n: number) => ({ uid: `f${n}`, label: `Users / folder ${n}`, message: 'Access denied (403)' });

describe('FailedFoldersWarning', () => {
  it('lists each folder as its own bullet, with the reason beside it', () => {
    render(<FailedFoldersWarning folders={[folder(1), folder(2)]} />);

    const bullets = screen.getAllByRole('listitem');
    expect(bullets).toHaveLength(2);
    expect(bullets[0]).toHaveTextContent('Users / folder 1: Access denied (403)');
    expect(bullets[1]).toHaveTextContent('Users / folder 2: Access denied (403)');
  });

  it('shows the error as code, and the folder name as plain text', () => {
    render(<FailedFoldersWarning folders={[folder(1)]} />);

    const [bullet] = screen.getAllByRole('listitem');
    expect(within(bullet).getByText('Access denied (403)').closest('code')).not.toBeNull();
    expect(within(bullet).queryByText('Users / folder 1')).not.toBeInTheDocument();
    expect(bullet.textContent).toContain('Users / folder 1');
    expect(bullet.querySelector('code')?.textContent).toBe('Access denied (403)');
  });

  it('says what the failure means', () => {
    render(<FailedFoldersWarning folders={[folder(1)]} />);

    expect(
      screen.getByText(/failed to retrieve whether the folders contain all supported resources/i)
    ).toBeInTheDocument();
    expect(
      screen.getByText(/you may still migrate these folders but they may contain resources that will be orphaned/i)
    ).toBeInTheDocument();
  });

  it('does not offer to try again', () => {
    render(<FailedFoldersWarning folders={[folder(1)]} />);

    expect(screen.queryByRole('button', { name: /try again/i })).not.toBeInTheDocument();
  });

  it('names the first ten folders and sums up the rest', () => {
    render(<FailedFoldersWarning folders={Array.from({ length: 13 }, (_, i) => folder(i + 1))} />);

    expect(screen.getAllByRole('listitem')[9]).toHaveTextContent('Users / folder 10');
    expect(screen.queryByText(/Users \/ folder 11/)).not.toBeInTheDocument();
    expect(screen.getByText('and 3 more folders')).toBeInTheDocument();
  });

  it('uses the singular for exactly one folder over the limit', () => {
    render(<FailedFoldersWarning folders={Array.from({ length: 11 }, (_, i) => folder(i + 1))} />);

    expect(screen.getByText('and 1 more folder')).toBeInTheDocument();
  });
});
