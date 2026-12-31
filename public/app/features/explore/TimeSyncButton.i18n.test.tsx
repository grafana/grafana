import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { TimeSyncButton } from './TimeSyncButton';

jest.mock('@grafana/i18n', () => ({
  ...jest.requireActual('@grafana/i18n'),
  t: (key: string, defaultValue: string) => {
    if (key === 'explore.time-sync-button.tooltip-unsync-all-views') {
      return 'Translated unsync tooltip';
    }
    if (key === 'explore.time-sync-button.tooltip-sync-all-views') {
      return 'Translated sync tooltip';
    }
    return defaultValue;
  },
}));

describe('TimeSyncButton', () => {
  it.each([
    { isSynced: true, label: 'Synced times', tooltip: 'Translated unsync tooltip' },
    { isSynced: false, label: 'Unsynced times', tooltip: 'Translated sync tooltip' },
  ])('shows a translated tooltip when isSynced is $isSynced', async ({ isSynced, label, tooltip }) => {
    render(<TimeSyncButton isSynced={isSynced} onClick={jest.fn()} />);
    await userEvent.hover(screen.getByRole('button', { name: label }));
    expect(await screen.findByRole('tooltip')).toHaveTextContent(tooltip);
  });
});
