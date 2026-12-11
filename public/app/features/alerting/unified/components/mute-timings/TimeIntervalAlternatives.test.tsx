import { render, screen } from 'test/test-utils';

import { usePluginBridge } from '../../hooks/usePluginBridge';

import { TimeIntervalAlternatives } from './TimeIntervalAlternatives';

jest.mock('../../hooks/usePluginBridge');
const mockUsePluginBridge = jest.mocked(usePluginBridge);

describe('TimeIntervalAlternatives', () => {
  it('points to a new silence and a new maintenance window when Maintenance windows is enabled', () => {
    mockUsePluginBridge.mockReturnValue({ loading: false, installed: true });

    render(<TimeIntervalAlternatives />);

    expect(screen.getByRole('link', { name: 'silence' })).toHaveAttribute(
      'href',
      expect.stringContaining('/alerting/silence/new')
    );
    expect(screen.getByRole('link', { name: 'maintenance window' })).toHaveAttribute(
      'href',
      expect.stringContaining('/a/grafana-maintenancewindows-app/maintenance-windows/new')
    );
  });

  it('names only silences where Maintenance windows is not enabled', () => {
    mockUsePluginBridge.mockReturnValue({ loading: false, installed: false });

    render(<TimeIntervalAlternatives />);

    expect(screen.getByRole('link', { name: 'silence' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'maintenance window' })).not.toBeInTheDocument();
  });
});
