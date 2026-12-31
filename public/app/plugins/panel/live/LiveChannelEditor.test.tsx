import { http, HttpResponse } from 'msw';
import { render, screen } from 'test/test-utils';

import {
  type CurrentUserDTO,
  type LiveChannelAddress,
  LiveChannelScope,
  OrgRole,
  type StandardEditorsRegistryItem,
} from '@grafana/data';
import { config, invalidateAPIDiscovery, setBackendSrv } from '@grafana/runtime';
import { mockComboboxRect } from '@grafana/test-utils';
import { getAPIDiscoveryHandlers } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';

import { LiveChannelEditor } from './LiveChannelEditor';

setBackendSrv(backendSrv);
setupMockServer();

beforeAll(() => {
  mockComboboxRect();
});

const originalUser = config.bootData.user;

const item: StandardEditorsRegistryItem<Partial<LiveChannelAddress>> = {
  id: 'channel',
  name: 'Channel',
  editor: LiveChannelEditor,
};

const discoveryHandlers = getAPIDiscoveryHandlers({
  served: { 'dashboard.grafana.app': ['v1beta1', 'v0alpha1'], 'folder.grafana.app': ['v1beta1'] },
  resources: {
    'dashboard.grafana.app/v1beta1': [
      { resource: 'dashboards', kind: 'Dashboard', namespaced: true, verbs: ['get', 'list', 'watch'] },
      { resource: 'snapshots', kind: 'Snapshot', namespaced: true, verbs: ['get', 'list'] },
    ],
    'dashboard.grafana.app/v0alpha1': [
      { resource: 'dashboards', kind: 'Dashboard', namespaced: true, verbs: ['get', 'list', 'watch'] },
    ],
    'folder.grafana.app/v1beta1': [
      { resource: 'folders', kind: 'Folder', namespaced: true, verbs: ['get', 'list', 'watch'] },
    ],
  },
});

beforeEach(() => {
  invalidateAPIDiscovery();
  server.use(http.get('/api/live/list', () => HttpResponse.json({ channels: [] })));
  config.bootData.user = { ...originalUser, uid: 'user-uid', orgRole: OrgRole.Viewer } satisfies CurrentUserDTO;
});

afterEach(() => {
  config.bootData.user = originalUser;
});

function renderWatchEditor() {
  const onChange = jest.fn();
  const result = render(
    <LiveChannelEditor
      value={{ scope: LiveChannelScope.Watch }}
      onChange={onChange}
      context={{ data: [] }}
      item={item}
    />
  );
  return { ...result, onChange };
}

it('offers only the resources that support watch, as group/version/resource', async () => {
  server.use(...discoveryHandlers);
  const { user } = renderWatchEditor();

  await user.click(screen.getByPlaceholderText('Select watchable resource'));

  const options = await screen.findAllByRole('option');
  expect(options.map((option) => option.textContent)).toEqual([
    'dashboard.grafana.app/v1beta1/dashboards',
    'dashboard.grafana.app/v0alpha1/dashboards',
    'folder.grafana.app/v1beta1/folders',
  ]);
});

it('watches the chosen resource for the current user', async () => {
  server.use(...discoveryHandlers);
  const { user, onChange } = renderWatchEditor();

  await user.click(screen.getByPlaceholderText('Select watchable resource'));
  await user.click(await screen.findByRole('option', { name: 'dashboard.grafana.app/v0alpha1/dashboards' }));

  expect(onChange).toHaveBeenCalledWith({
    scope: LiveChannelScope.Watch,
    stream: 'dashboard.grafana.app',
    path: 'v0alpha1/dashboards/user-uid',
  });
});

it('offers no resources when discovery fails', async () => {
  server.use(http.get('/apis', () => HttpResponse.json({}, { status: 500 })));
  const { user } = renderWatchEditor();

  await user.click(screen.getByPlaceholderText('Select watchable resource'));

  expect(await screen.findByText('No options found.')).toBeInTheDocument();
  expect(screen.queryByRole('option')).not.toBeInTheDocument();
});
