import { act, screen, waitFor, within } from '@testing-library/react';
import { Observable, of, throwError } from 'rxjs';
import { render } from 'test/test-utils';

import { type SettingsFieldComponentProps } from '@grafana/data';
import { usePluginComponent } from '@grafana/runtime';
import {
  getPluginSettingsObject,
  loadSettingsSchema,
  type PluginSettingsObject,
  updatePluginSettingsObject,
} from '@grafana/runtime/internal';
import { mockComboboxRect } from '@grafana/test-utils';
import { contextSrv } from 'app/core/services/context_srv';

import { type SettingsJsonSchema } from '../types';

import { SchemaSettings } from './SchemaSettings';
import { REFETCH_DEBOUNCE_MS } from './form/optionsFrom';
import { schemaItem } from './testUtils';

const fetchMock = jest.fn();

jest.mock('@grafana/runtime', () => {
  const actual = jest.requireActual('@grafana/runtime');
  return Object.defineProperty(
    { ...actual, usePluginComponent: jest.fn(), getBackendSrv: () => ({ fetch: fetchMock }) },
    // A re-assignable export the router reads: it must stay a live binding
    'locationService',
    { enumerable: true, get: () => actual.locationService }
  );
});

jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  getPluginSettingsObject: jest.fn(),
  loadSettingsSchema: jest.fn(),
  updatePluginSettingsObject: jest.fn(),
}));

const getSettings = jest.mocked(getPluginSettingsObject);
const updateSettings = jest.mocked(updatePluginSettingsObject);
const loadSchema = jest.mocked(loadSettingsSchema);
const usePlugin = jest.mocked(usePluginComponent);

const PLUGIN_ID = 'acme-app';
const RESOURCES = `/api/plugins/${PLUGIN_ID}/resources`;

function mockStored(jsonData: Record<string, unknown>) {
  const stored: PluginSettingsObject = {
    pluginId: PLUGIN_ID,
    source: 'app-platform',
    namespace: 'default',
    resourceVersion: '1',
    annotations: {},
    enabled: true,
    pinned: true,
    jsonData,
    secureKeys: [],
  };
  getSettings.mockResolvedValue(stored);
  updateSettings.mockImplementation(async (_id, update) => ({
    settings: { ...stored, jsonData: update.jsonData ?? {} },
    dryRun: false,
    dryRunSupported: true,
  }));
}

function setup(properties: Record<string, SettingsJsonSchema>) {
  loadSchema.mockResolvedValue(schemaItem(PLUGIN_ID, { properties }, [{ key: 'apiKey' }]));
  return render(<SchemaSettings pluginId={PLUGIN_ID} />);
}

function lastJsonData() {
  const calls = updateSettings.mock.calls;
  return calls[calls.length - 1][1].jsonData;
}

beforeAll(() => {
  mockComboboxRect();
});

let hasPermission: jest.SpiedFunction<typeof contextSrv.hasPermission>;

beforeEach(() => {
  jest.clearAllMocks();
  hasPermission?.mockRestore();
  hasPermission = jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  HTMLElement.prototype.scrollIntoView = jest.fn();
});

describe('plugin field components', () => {
  const properties = {
    proxy: { type: 'boolean', title: 'Proxy' },
    note: { type: 'string', title: 'Note' },
    path: {
      type: 'string',
      title: 'Path',
      description: 'Endpoint path',
      'x-grafana-escape': { component: 'acme-app/path/v1' },
      'x-grafana-when': { visible: { required: ['proxy'], properties: { proxy: { const: true } } } },
    },
    apiKey: { type: 'string', title: 'Key', writeOnly: true },
  };

  const PathEditor = jest.fn((props: SettingsFieldComponentProps<string>) => (
    <>
      <input
        id={props.id}
        aria-describedby={props.describedBy}
        disabled={props.disabled}
        value={props.value ?? ''}
        onChange={(e) => props.onChange(e.currentTarget.value || undefined)}
      />
      <button type="button" onClick={() => props.onValidate('Start with /')}>
        report
      </button>
      <button type="button" onClick={() => props.onValidate(undefined)}>
        clear
      </button>
    </>
  ));
  const lastProps = () => PathEditor.mock.calls[PathEditor.mock.calls.length - 1][0];

  async function renderEditor(stored: Record<string, unknown> = { proxy: true, path: 'x', apiKey: 'stray' }) {
    usePlugin.mockReturnValue({ component: PathEditor as never, isLoading: false });
    mockStored(stored);
    const result = setup(properties);
    await screen.findByRole('textbox', { name: 'Path' });
    return result;
  }

  it('passes the live values without secrets, its schema node, and the ids to wire up', async () => {
    const { user } = await renderEditor();
    const props = lastProps();
    expect(props.values).toEqual({ proxy: true, path: 'x' });
    expect(Object.isFrozen(props.values)).toBe(true);
    expect(props.schema).toMatchObject({ title: 'Path', 'x-grafana-escape': { component: 'acme-app/path/v1' } });
    expect(props.disabled).toBe(false);
    expect(props.error).toBeUndefined();
    // Grafana's label and description point at the input the component put the ids on
    const input = screen.getByRole('textbox', { name: 'Path' });
    expect(input).toHaveAttribute('id', props.id);
    expect(input).toHaveAccessibleDescription('Endpoint path');

    await user.type(screen.getByRole('textbox', { name: 'Note' }), 'n');
    expect(lastProps().values).toEqual({ proxy: true, path: 'x', note: 'n' });
  });

  it('blocks Save with its own message until it clears it', async () => {
    const { user } = await renderEditor();
    await user.type(screen.getByRole('textbox', { name: 'Note' }), 'n');
    await user.click(screen.getByRole('button', { name: 'report' }));

    const input = screen.getByRole('textbox', { name: 'Path' });
    expect(input).toHaveAccessibleDescription(/Endpoint path.*Start with \//);
    expect(lastProps().error).toBe('Start with /');

    await user.click(screen.getByRole('button', { name: 'Save' }));
    const summary = screen.getByRole('alert', { name: 'Some settings need your attention' });
    expect(within(summary).getByText('Path: Start with /')).toBeInTheDocument();
    expect(updateSettings).not.toHaveBeenCalled();
    await waitFor(() => expect(input).toHaveFocus());

    await user.click(screen.getByRole('button', { name: 'clear' }));
    expect(screen.queryByText('Start with /')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
  });

  it('drops the message of a component a condition hides', async () => {
    const { user } = await renderEditor();
    await user.click(screen.getByRole('button', { name: 'report' }));
    await user.click(screen.getByRole('switch', { name: 'Proxy' }));
    expect(screen.queryByRole('textbox', { name: 'Path' })).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
    expect(lastJsonData()).toMatchObject({ proxy: false });

    // Shown again, it starts without a message
    await user.click(screen.getByRole('switch', { name: 'Proxy' }));
    expect(await screen.findByRole('textbox', { name: 'Path' })).not.toHaveAccessibleDescription(/Start with/);
  });

  it('ignores messages from a component that is gone', async () => {
    const { user } = await renderEditor();
    const { onValidate } = lastProps();
    await user.click(screen.getByRole('switch', { name: 'Proxy' }));
    act(() => onValidate('late'));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
  });

  it('is disabled, with its wrapper, when the user may not change it', async () => {
    hasPermission.mockImplementation((action) => action !== 'plugins:write');
    usePlugin.mockReturnValue({ component: PathEditor as never, isLoading: false });
    mockStored({ proxy: true });
    setup({ ...properties, path: { ...properties.path, 'x-grafana-requires': 'plugins:write' } });
    const input = await screen.findByRole('textbox', { name: 'Path' });
    expect(lastProps().disabled).toBe(true);
    expect(input).toBeDisabled();
    expect(input.closest('fieldset')).toBeDisabled();
  });

  it('keeps working for a component that only uses value and onChange', async () => {
    usePlugin.mockReturnValue({
      component: (({ value, onChange }: SettingsFieldComponentProps<string>) => (
        <input aria-label="legacy" value={value ?? ''} onChange={(e) => onChange(e.currentTarget.value)} />
      )) as never,
      isLoading: false,
    });
    mockStored({ proxy: true });
    const { user } = setup(properties);
    await user.type(await screen.findByRole('textbox', { name: 'legacy' }), '/v1');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
    expect(lastJsonData()).toMatchObject({ path: '/v1' });
  });
});

describe('choices from the plugin (x-grafana-options-from)', () => {
  const properties = {
    region: { type: 'string', title: 'Region' },
    note: { type: 'string', title: 'Note' },
    cluster: {
      type: 'string',
      title: 'Cluster',
      description: 'Where to send',
      'x-grafana-options-from': { path: '/clusters', params: { region: 'region' }, value: 'id', label: 'name' },
    },
    tags: { type: 'array', title: 'Tags', items: { type: 'string' }, 'x-grafana-options-from': { path: '/tags' } },
  };

  const clusters: Record<string, Array<{ id: string; name: string }>> = {
    eu: [
      { id: 'eu-1', name: 'Frankfurt' },
      { id: 'eu-2', name: 'Dublin' },
    ],
    us: [{ id: 'us-1', name: 'Ohio' }],
  };

  /** Answers like the plugin would; `failClusters` makes the next clusters request fail */
  function serve({ failClusters = false } = {}) {
    let fail = failClusters;
    fetchMock.mockImplementation(({ url }: { url: string }) => {
      const parsed = new URL(url, 'http://localhost');
      if (parsed.pathname === `${RESOURCES}/tags`) {
        return of({ data: { items: ['alpha', 'beta'] } });
      }
      if (fail) {
        fail = false;
        return throwError(() => ({ status: 500, data: { message: 'upstream down' } }));
      }
      return of({ data: clusters[parsed.searchParams.get('region') ?? ''] ?? [] });
    });
  }

  const clusterCalls = () =>
    fetchMock.mock.calls.map(([options]) => options.url).filter((url: string) => url.includes('/clusters'));

  async function renderChoices(stored: Record<string, unknown>) {
    mockStored(stored);
    const result = setup(properties);
    await screen.findByRole('combobox', { name: 'Cluster' });
    return result;
  }

  it('fetches the choices with the values they depend on and stores the picked value', async () => {
    serve();
    const { user } = await renderChoices({ region: 'eu' });
    await waitFor(() => expect(clusterCalls()).toEqual([`${RESOURCES}/clusters?region=eu`]));
    expect(fetchMock).toHaveBeenCalledWith(expect.objectContaining({ method: 'GET', showErrorAlert: false }));

    await user.click(screen.getByRole('combobox', { name: 'Cluster' }));
    await user.click(await screen.findByRole('option', { name: 'Dublin' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
    expect(lastJsonData()).toEqual({ region: 'eu', cluster: 'eu-2' });
  });

  it('refetches once after typing stops in a setting the list depends on', async () => {
    serve();
    const { user } = await renderChoices({ region: 'eu' });
    await waitFor(() => expect(clusterCalls()).toHaveLength(1));

    const region = screen.getByRole('textbox', { name: 'Region' });
    await user.clear(region);
    await user.type(region, 'us');
    await waitFor(() => expect(clusterCalls()).toHaveLength(2));
    expect(clusterCalls()[1]).toBe(`${RESOURCES}/clusters?region=us`);
    // Nothing for the values in between
    await act(() => new Promise((resolve) => setTimeout(resolve, REFETCH_DEBOUNCE_MS * 2)));
    expect(clusterCalls()).toHaveLength(2);

    await user.click(screen.getByRole('combobox', { name: 'Cluster' }));
    expect(await screen.findByRole('option', { name: 'Ohio' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'Frankfurt' })).not.toBeInTheDocument();
  });

  it('fetches nothing while a setting the list depends on is empty, and says so', async () => {
    serve();
    await renderChoices({});
    expect(screen.getByRole('combobox', { name: 'Cluster' })).toHaveAccessibleDescription(
      /Where to send.*once the settings they depend on are set/
    );
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1)); // tags only
    expect(clusterCalls()).toEqual([]);
  });

  it('keeps a stored value the list no longer has, and says it is not available', async () => {
    serve();
    const { user } = await renderChoices({ region: 'eu', cluster: 'eu-9', tags: ['alpha', 'gone'] });
    await waitFor(() => expect(screen.getByRole('combobox', { name: 'Cluster' })).toHaveValue('eu-9 (not available)'));
    await user.click(screen.getByRole('combobox', { name: 'Tags' }));
    expect(await screen.findByRole('option', { name: 'gone (not available)' })).toBeInTheDocument();
    expect(screen.getByRole('option', { name: 'beta' })).toBeInTheDocument();
    await user.keyboard('{Escape}');

    // Saving keeps it, as the server checks the type only
    await user.type(screen.getByRole('textbox', { name: 'Note' }), 'n');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
    expect(lastJsonData()).toMatchObject({ cluster: 'eu-9', tags: ['alpha', 'gone'] });
  });

  it('shows a failed fetch in the field, lets the user retry, and does not block Save', async () => {
    serve({ failClusters: true });
    const { user } = await renderChoices({ region: 'eu', cluster: 'eu-1' });
    const cluster = screen.getByRole('combobox', { name: 'Cluster' });
    await waitFor(() => expect(cluster).toHaveAccessibleDescription(/could not be loaded: upstream down/));
    expect(cluster).toHaveValue('eu-1');

    await user.type(screen.getByRole('textbox', { name: 'Note' }), 'n');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));

    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(cluster).toHaveValue('Frankfurt'));
    expect(clusterCalls()).toHaveLength(2);
  });

  it('reports an answer that is not a list', async () => {
    fetchMock.mockImplementation(() => of({ data: { clusters: [] } }));
    await renderChoices({ region: 'eu' });
    await waitFor(() =>
      expect(screen.getByRole('combobox', { name: 'Cluster' })).toHaveAccessibleDescription(/not answer with a list/)
    );
  });

  it('cancels the request in flight when the values change and on unmount', async () => {
    const teardowns: string[] = [];
    fetchMock.mockImplementation(({ url }: { url: string }) => new Observable(() => () => teardowns.push(url)));
    const { user, unmount } = await renderChoices({ region: 'eu' });
    await waitFor(() => expect(clusterCalls()).toHaveLength(1));

    await user.type(screen.getByRole('textbox', { name: 'Region' }), '2');
    expect(teardowns).toEqual([`${RESOURCES}/clusters?region=eu`]);
    await waitFor(() => expect(clusterCalls()).toHaveLength(2));

    unmount();
    expect(teardowns).toEqual(expect.arrayContaining([`${RESOURCES}/clusters?region=eu2`, `${RESOURCES}/tags`]));
  });
});
