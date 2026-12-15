import { render, screen } from '@testing-library/react';

import { toDataFrame } from '@grafana/data';
import { useFlagGrafanaDeprecationsV14, useFlagTableRefresh } from '@grafana/runtime/internal';

import { PluginTable } from './PluginTable';

jest.mock('@grafana/runtime/internal', () => ({
  useFlagGrafanaDeprecationsV14: jest.fn(),
  useFlagTableRefresh: jest.fn(),
}));
jest.mock('@grafana/ui', () => ({ Table: () => <div>Legacy table</div> }));
jest.mock('@grafana/ui/unstable', () => ({
  TableNG: ({ tableRefreshEnabled }: { tableRefreshEnabled: boolean }) => (
    <div>New table {String(tableRefreshEnabled)}</div>
  ),
}));

const props = { data: toDataFrame({ fields: [] }), width: 400, height: 200 };

it.each([
  [false, true, 'Legacy table'],
  [true, false, 'New table false'],
  [true, true, 'New table true'],
] as const)('selects the renderer for plugin toggle %s and table.refresh %s', async (enabled, refresh, expected) => {
  jest.mocked(useFlagTableRefresh).mockReturnValue(refresh);
  jest.mocked(useFlagGrafanaDeprecationsV14).mockReturnValue(enabled);
  render(<PluginTable {...props} />);
  expect(await screen.findByText(expected)).toBeInTheDocument();
});

it('preserves precomputed footers while the toggle is enabled', () => {
  jest.mocked(useFlagGrafanaDeprecationsV14).mockReturnValue(true);
  render(<PluginTable {...props} footerValues={['Total']} />);
  expect(screen.getByText('Legacy table')).toBeInTheDocument();
});
