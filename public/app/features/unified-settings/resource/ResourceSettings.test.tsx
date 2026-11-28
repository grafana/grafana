import { screen, waitFor } from '@testing-library/react';
import { render } from 'test/test-utils';

import { type BackendSrv, getBackendSrv } from '@grafana/runtime';
import { mockComboboxRect } from '@grafana/test-utils';

import { SETTINGS_MANIFEST } from '../hub/manifest';
import { CORE_SETTINGS_OWNER } from '../types';

import { ResourceSettings } from './ResourceSettings';
import { resetResourceApiCacheForTests } from './api';
import preferencesOpenApi from './fixtures/preferences.grafana.app-v1.openapi.json';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

// The real picker searches dashboards; what matters here is the value it is given and the one it reports
jest.mock('app/core/components/Select/DashboardPicker', () => ({
  DashboardPicker: ({
    inputId,
    value,
    onChange,
  }: {
    inputId: string;
    value?: string;
    onChange: (dashboard?: { uid: string }) => void;
  }) => (
    <input
      id={inputId}
      data-testid="dashboard-picker"
      value={value ?? ''}
      onChange={(e) => onChange(e.currentTarget.value ? { uid: e.currentTarget.value } : undefined)}
    />
  ),
}));

const OBJECT_URL = '/apis/preferences.grafana.app/v1/namespaces/default/preferences/namespace';
const backend = { get: jest.fn(), patch: jest.fn(), post: jest.fn() };
const resource = {
  kind: 'resource' as const,
  group: 'preferences.grafana.app',
  version: 'v1',
  resource: 'preferences',
  name: 'namespace',
  namespaced: true as const,
};

function stored(spec: Record<string, unknown>, resourceVersion = '12', annotations: Record<string, string> = {}) {
  return {
    apiVersion: 'preferences.grafana.app/v1',
    kind: 'Preferences',
    metadata: { resourceVersion, annotations },
    spec,
  };
}

function serve(object: unknown) {
  backend.get.mockImplementation(async (url: string) => {
    if (url.startsWith('/openapi/v3/')) {
      return preferencesOpenApi;
    }
    if (url === OBJECT_URL) {
      if (object instanceof Error || (typeof object === 'object' && object !== null && 'status' in object)) {
        throw object;
      }
      return structuredClone(object);
    }
    throw new Error(`unexpected ${url}`);
  });
}

function setup() {
  return render(<ResourceSettings resource={resource} />);
}

beforeEach(() => {
  jest.clearAllMocks();
  resetResourceApiCacheForTests();
  jest.mocked(getBackendSrv).mockReturnValue(backend as unknown as BackendSrv);
  serve(stored({ theme: 'dark', timezone: 'utc' }));
});

describe('ResourceSettings', () => {
  it('renders the fields of the kind from its OpenAPI with the stored values', async () => {
    setup();
    expect(await screen.findByRole('textbox', { name: 'Theme' })).toHaveValue('dark');
    expect(screen.getByRole('textbox', { name: 'Timezone' })).toHaveValue('utc');
    expect(screen.getByRole('textbox', { name: 'Language' })).toHaveValue('');
    expect(screen.getByRole('textbox', { name: 'Theme' })).toHaveAccessibleDescription('user interface theme');
  });

  it('saves a merge patch of spec guarded by the loaded version', async () => {
    backend.patch.mockResolvedValue(stored({ theme: 'light', language: 'en' }, '13'));
    const { user } = setup();
    const theme = await screen.findByRole('textbox', { name: 'Theme' });
    await user.clear(theme);
    await user.type(theme, 'light');
    await user.clear(screen.getByRole('textbox', { name: 'Timezone' }));
    await user.type(screen.getByRole('textbox', { name: 'Language' }), 'en');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(backend.patch).toHaveBeenCalledTimes(1));
    expect(backend.patch).toHaveBeenCalledWith(
      OBJECT_URL,
      { metadata: { resourceVersion: '12' }, spec: { theme: 'light', timezone: null, language: 'en' } },
      { showErrorAlert: false, headers: { 'Content-Type': 'application/merge-patch+json' } }
    );
    expect(await screen.findByText('Saved')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  });

  it('maps the causes of a 422 onto the fields', async () => {
    backend.patch.mockRejectedValue({
      status: 422,
      data: {
        kind: 'Status',
        code: 422,
        message: 'Preferences "namespace" is invalid',
        details: {
          causes: [
            { field: 'spec.theme', message: 'unknown theme' },
            { field: 'metadata.name', message: 'not yours' },
          ],
        },
      },
    });
    const { user } = setup();
    await user.type(await screen.findByRole('textbox', { name: 'Theme' }), 'x');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    expect(await screen.findByText('unknown theme')).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Theme' })).toHaveAccessibleDescription(/unknown theme/);
    // The field errors are the summary; the Kubernetes sentence would only repeat them
    expect(screen.getByRole('alert', { name: 'Some settings need your attention' })).toBeInTheDocument();
    expect(screen.getByText('Theme: unknown theme')).toBeInTheDocument();
    expect(screen.queryByText('Preferences "namespace" is invalid')).not.toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Theme' })).toHaveFocus());
    expect(screen.getByText('metadata.name: not yours')).toBeInTheDocument();
  });

  it('offers a reload on 409 and shows the current values after it', async () => {
    backend.patch.mockRejectedValue({ status: 409, data: { kind: 'Status', code: 409, message: 'modified' } });
    const { user } = setup();
    await user.type(await screen.findByRole('textbox', { name: 'Theme' }), 'x');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('These settings were changed elsewhere')).toBeInTheDocument();

    serve(stored({ theme: 'light' }, '14'));
    await user.click(screen.getByRole('button', { name: 'Reload settings' }));
    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Theme' })).toHaveValue('light'));
    expect(screen.queryByText('These settings were changed elsewhere')).not.toBeInTheDocument();
  });

  it('creates the object when it does not exist yet', async () => {
    serve({ status: 404, data: {} });
    backend.post.mockResolvedValue(stored({ theme: 'light' }, '1'));
    const { user } = setup();
    await user.type(await screen.findByRole('textbox', { name: 'Theme' }), 'light');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(backend.post).toHaveBeenCalledWith(
        '/apis/preferences.grafana.app/v1/namespaces/default/preferences',
        expect.objectContaining({ kind: 'Preferences', metadata: { name: 'namespace' }, spec: { theme: 'light' } }),
        { showErrorAlert: false }
      )
    );
  });

  it('locks only the keys the manager set, and says who manages them', async () => {
    serve(
      stored({ theme: 'dark', timezone: 'utc' }, '12', {
        'grafana.app/managedBy': 'terraform',
        'grafana.app/managerId': 'main.tf',
        'settings.grafana.app/managed-keys': JSON.stringify(['theme']),
      })
    );
    setup();
    const theme = await screen.findByRole('textbox', { name: 'Theme' });
    expect(theme).toBeDisabled();
    expect(theme).toHaveAccessibleDescription(/This value cannot be changed here/);
    expect(screen.getByText('Managed by Terraform')).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Timezone' })).toBeEnabled();
  });

  it('locks nothing on a managed object that names no managed keys', async () => {
    serve(stored({ theme: 'dark' }, '12', { 'grafana.app/managedBy': 'kubectl', 'grafana.app/managerId': 'ci' }));
    setup();
    expect(await screen.findByRole('textbox', { name: 'Theme' })).toBeEnabled();
    expect(screen.queryByText(/Managed by/)).not.toBeInTheDocument();
  });

  it('focuses the summary when a failed save names no field', async () => {
    backend.patch.mockRejectedValue({ status: 500, data: { message: 'storage is down' } });
    const { user } = setup();
    await user.type(await screen.findByRole('textbox', { name: 'Theme' }), 'x');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const alert = await screen.findByRole('alert', { name: 'The settings could not be saved' });
    expect(alert).toHaveTextContent('storage is down');
    await waitFor(() => expect(alert).toHaveFocus());
  });

  it('keeps focus on the form after Discard', async () => {
    const { user } = setup();
    await user.type(await screen.findByRole('textbox', { name: 'Theme' }), 'x');
    await user.click(screen.getByRole('button', { name: 'Discard changes' }));
    expect(screen.getByRole('textbox', { name: 'Theme' })).toHaveValue('dark');
    // Discard disables itself, so focus moves to the first field instead of dropping to the page
    await waitFor(() => expect(document.activeElement?.tagName).toBe('INPUT'));
  });

  it('explains when the kind is not in the OpenAPI', async () => {
    backend.get.mockImplementation(async (url: string) => (url.startsWith('/openapi/') ? preferencesOpenApi : {}));
    render(<ResourceSettings resource={{ ...resource, resource: 'dashboards' }} />);
    expect(await screen.findByText('These settings cannot be shown')).toBeInTheDocument();
  });

  it('shows a load failure with a retry', async () => {
    serve({ status: 403, data: { message: 'denied' } });
    const { user } = setup();
    expect(await screen.findByText('You do not have access to these settings.')).toBeInTheDocument();
    serve(stored({ theme: 'dark' }));
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('textbox', { name: 'Theme' })).toHaveValue('dark');
  });
});

describe('ResourceSettings with the org preferences overlay', () => {
  const source = SETTINGS_MANIFEST.find((entry) => entry.pluginId === CORE_SETTINGS_OWNER)!.source;
  if (source.kind !== 'resource') {
    throw new Error('org preferences are a resource destination');
  }
  const everything = {
    theme: 'dark',
    homeDashboardUID: 'abc',
    homeURL: '/from-config',
    navbar: { bookmarkUrls: ['/a'] },
    queryHistory: { homeTab: 'starred' },
  };

  beforeAll(() => {
    mockComboboxRect();
  });

  it('shows only the presented fields, with their wording and choices', async () => {
    serve(stored(everything));
    render(<ResourceSettings resource={source} />);
    expect(await screen.findByRole('radio', { name: 'Dark' })).toBeChecked();
    expect(screen.getByRole('group', { name: 'Interface theme' })).toBeInTheDocument();
    for (const option of ['System preference', 'Light']) {
      expect(screen.getByRole('radio', { name: option })).not.toBeChecked();
    }
    expect(screen.getByTestId('dashboard-picker')).toHaveValue('abc');
    expect(screen.getByLabelText('Home Dashboard')).toBe(screen.getByTestId('dashboard-picker'));
    expect(screen.getByRole('combobox', { name: 'Time zone picker' })).toHaveAttribute('id', 'settings-input-timezone');
    expect(screen.getByRole('combobox', { name: 'Week start' })).toHaveValue('Default');
    expect(screen.getByRole('combobox', { name: 'Language' })).toHaveValue('Default');
    expect(screen.queryByText(/one of:/)).not.toBeInTheDocument();
    expect(screen.queryByText(/bookmark/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/home url/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/home tab/i)).not.toBeInTheDocument();
    expect(screen.queryByText('*')).not.toBeInTheDocument();
  });

  it('checks no theme while none is stored, and shows the default week start and language', async () => {
    serve(stored({}));
    render(<ResourceSettings resource={source} />);
    expect(await screen.findByRole('radio', { name: 'Dark' })).not.toBeChecked();
    expect(screen.getByRole('combobox', { name: 'Week start' })).toHaveValue('Default');
  });

  it('patches only what changed and leaves hidden values alone', async () => {
    serve(stored(everything));
    backend.patch.mockResolvedValue(stored({ ...everything, theme: 'light' }, '13'));
    const { user } = render(<ResourceSettings resource={source} />);
    await user.click(await screen.findByRole('radio', { name: 'Light' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(backend.patch).toHaveBeenCalledTimes(1));
    expect(backend.patch.mock.calls[0][1]).toEqual({ metadata: { resourceVersion: '12' }, spec: { theme: 'light' } });
  });

  it('clears a stored choice when Default is picked', async () => {
    serve(stored({ ...everything, weekStart: 'monday' }));
    backend.patch.mockResolvedValue(stored(everything, '13'));
    const { user } = render(<ResourceSettings resource={source} />);
    const weekStart = await screen.findByRole('combobox', { name: 'Week start' });
    expect(weekStart).toHaveValue('Monday');
    await user.click(weekStart);
    await user.click(await screen.findByRole('option', { name: 'Default' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(backend.patch).toHaveBeenCalledTimes(1));
    expect(backend.patch.mock.calls[0][1]).toEqual({ metadata: { resourceVersion: '12' }, spec: { weekStart: null } });
  });
});
