import { OpenFeatureProvider } from '@openfeature/react-sdk';
import { render, screen } from '@testing-library/react';

import { toDataFrame } from '@grafana/data';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { PluginTable } from './PluginTable';

jest.mock('@grafana/ui', () => ({ Table: () => <div>Legacy table</div> }));
jest.mock('@grafana/ui/unstable', () => ({
  TableNG: ({ tableRefreshEnabled }: { tableRefreshEnabled: boolean }) => (
    <div>New table {String(tableRefreshEnabled)}</div>
  ),
}));

const props = { data: toDataFrame({ fields: [] }), width: 400, height: 200 };

afterEach(() => setTestFlags({}));

it.each([
  [false, true, 'Legacy table'],
  [true, false, 'New table false'],
  [true, true, 'New table true'],
] as const)('selects the renderer for plugin toggle %s and table.refresh %s', async (enabled, refresh, expected) => {
  setTestFlags({ [FlagKeys.TableRefresh]: refresh, [FlagKeys.GrafanaDeprecationsV14]: enabled });
  render(
    <OpenFeatureProvider domain="plugin">
      <PluginTable {...props} maxHeight={50} />
    </OpenFeatureProvider>
  );
  const table = await screen.findByText(expected);
  if (enabled) {
    expect(table.parentElement).toHaveStyle({ height: '200px' });
    expect(table.parentElement?.style.maxHeight).toBe('');
  }
});

it('preserves precomputed footers while the toggle is enabled', () => {
  setTestFlags({ [FlagKeys.GrafanaDeprecationsV14]: true });
  render(<PluginTable {...props} footerValues={['Total']} />);
  expect(screen.getByText('Legacy table')).toBeInTheDocument();
});

it('preserves plugin-provided actions', () => {
  setTestFlags({ [FlagKeys.GrafanaDeprecationsV14]: true });
  render(<PluginTable {...props} getActions={() => []} />);
  expect(screen.getByText('Legacy table')).toBeInTheDocument();
});

it('keeps field reducers from adding a footer to a plugin table', () => {
  setTestFlags({ [FlagKeys.GrafanaDeprecationsV14]: true });
  const data = toDataFrame({
    fields: [{ name: 'value', values: [1], config: { custom: { footer: { reducers: ['sum'] } } } }],
  });
  render(<PluginTable {...props} data={data} />);
  expect(screen.getByText('Legacy table')).toBeInTheDocument();
});
