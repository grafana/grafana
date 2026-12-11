import { render, screen } from 'test/test-utils';

import { usePluginBridge } from '../../hooks/usePluginBridge';

import { SilenceAlternatives } from './SilenceAlternatives';

jest.mock('../../hooks/usePluginBridge');
const mockUsePluginBridge = jest.mocked(usePluginBridge);

describe('SilenceAlternatives', () => {
  it('points to time intervals and to a new maintenance window when Maintenance windows is enabled', () => {
    mockUsePluginBridge.mockReturnValue({ loading: false, installed: true });

    render(<SilenceAlternatives />);

    expect(screen.getByRole('link', { name: 'time interval' })).toHaveAttribute(
      'href',
      expect.stringContaining('/alerting/routes')
    );
    expect(screen.getByRole('link', { name: 'maintenance window' })).toHaveAttribute(
      'href',
      expect.stringContaining('/a/grafana-maintenancewindows-app/maintenance-windows/new')
    );
  });

  it('names only time intervals where Maintenance windows is not enabled', () => {
    mockUsePluginBridge.mockReturnValue({ loading: false, installed: false });

    render(<SilenceAlternatives />);

    expect(screen.getByRole('link', { name: 'time interval' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'maintenance window' })).not.toBeInTheDocument();
  });
});
