import { render, screen } from 'test/test-utils';

import { type PluginExtensionLink, PluginExtensionTypes } from '@grafana/data';
import { usePluginLinks } from '@grafana/runtime';

import { DataSourceReadOnlyMessage, readOnlyMessage } from './DataSourceReadOnlyMessage';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  usePluginLinks: jest.fn(),
}));

const dataSource = { type: 'loki', uid: 'grafanacloud-logs', name: 'grafanacloud-logs', typeName: 'Loki' };
const link = (pluginId: string): PluginExtensionLink => ({
  id: `${pluginId}-link`,
  pluginId,
  type: PluginExtensionTypes.link,
  title: 'Configure in Database configurations',
  description: 'Change retention',
  path: '/a/grafana-dbcfg-app/logs',
});

describe('DataSourceReadOnlyMessage', () => {
  it('says where an app configures the data source', () => {
    jest.mocked(usePluginLinks).mockReturnValue({ links: [link('grafana-dbcfg-app')], isLoading: false });
    render(<DataSourceReadOnlyMessage dataSource={dataSource} />);

    expect(screen.queryByText(readOnlyMessage)).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Configure in Database configurations' })).toHaveAttribute(
      'href',
      '/a/grafana-dbcfg-app/logs'
    );
  });

  it('sends people to their server admin when no allowed app configures it', () => {
    jest.mocked(usePluginLinks).mockReturnValue({ links: [link('some-other-app')], isLoading: false });
    render(<DataSourceReadOnlyMessage dataSource={dataSource} />);

    expect(screen.getByText(readOnlyMessage)).toBeInTheDocument();
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
  });
});
