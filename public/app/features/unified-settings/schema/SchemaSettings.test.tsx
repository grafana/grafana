import { act, screen, waitFor, within } from '@testing-library/react';
import { of, throwError } from 'rxjs';
import { render } from 'test/test-utils';

import { getPluginSettings, locationService, updateAppPluginSettings, usePluginComponent } from '@grafana/runtime';
import { mockComboboxRect } from '@grafana/test-utils';
import { contextSrv } from 'app/core/services/context_srv';
import { isOnPrem } from 'app/core/utils/isOnPrem';

import { SchemaSettings } from './SchemaSettings';
import { fixtures } from './testUtils';

const fetchMock = jest.fn();

jest.mock('@grafana/runtime', () => {
  const actual = jest.requireActual('@grafana/runtime');
  return Object.defineProperty(
    {
      ...actual,
      getPluginSettings: jest.fn(),
      updateAppPluginSettings: jest.fn(),
      usePluginComponent: jest.fn(),
      getBackendSrv: () => ({ fetch: fetchMock }),
      DataSourcePicker: ({
        inputId,
        type,
        current,
        onChange,
      }: {
        inputId: string;
        type: string;
        current: string | null;
        onChange: (ds: { uid: string }) => void;
      }) => (
        <input
          id={inputId}
          aria-label={`picker for ${type}`}
          value={current ?? ''}
          onChange={(e) => onChange({ uid: e.currentTarget.value })}
        />
      ),
    },
    // `locationService` is a re-assignable export: tests replace it per render, so it must stay a live binding
    'locationService',
    { enumerable: true, get: () => actual.locationService }
  );
});

jest.mock('app/core/utils/isOnPrem', () => ({ isOnPrem: jest.fn() }));

jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  CodeEditor: ({ value, onBlur }: { value: string; onBlur: (v: string) => void }) => (
    <textarea aria-label="code editor" defaultValue={value} onBlur={(e) => onBlur(e.currentTarget.value)} />
  ),
}));

const getSettings = jest.mocked(getPluginSettings);
const updateSettings = jest.mocked(updateAppPluginSettings);
let hasPermission: jest.SpiedFunction<typeof contextSrv.hasPermission>;
const usePlugin = jest.mocked(usePluginComponent);
const isOnPremMock = jest.mocked(isOnPrem);

const PLUGIN_ID = 'grafana-pocsettings-app';

function mockStored(stored: Record<string, unknown> = {}, secureJsonFields: Record<string, boolean> = {}) {
  getSettings.mockResolvedValue({
    enabled: true,
    pinned: true,
    jsonData: stored,
    secureJsonFields,
  } as never);
}

function setup(options: { item?: ReturnType<typeof fixtures.reference>; hash?: string } = {}) {
  return render(<SchemaSettings pluginId={PLUGIN_ID} item={options.item ?? fixtures.reference()} />, {
    historyOptions: { initialEntries: [`/admin/plugin-settings/${PLUGIN_ID}${options.hash ?? ''}`] },
  });
}

async function renderLoaded(options: Parameters<typeof setup>[0] = {}) {
  const result = setup(options);
  await screen.findByRole('textbox', { name: /service url/i });
  return result;
}

interface Payload {
  jsonData: Record<string, unknown>;
  secureJsonData: Record<string, string>;
}

function respond(data: unknown) {
  fetchMock.mockReturnValue(of({ data }));
}

function respondOnce(data: unknown) {
  fetchMock.mockReturnValueOnce(of({ data }));
}

function failOnce(error: unknown) {
  fetchMock.mockReturnValueOnce(throwError(() => error));
}

function lastPayload(): Payload {
  const payload = updateSettings.mock.calls[updateSettings.mock.calls.length - 1][1];
  return { jsonData: payload.jsonData ?? {}, secureJsonData: payload.secureJsonData ?? {} };
}

beforeAll(() => {
  mockComboboxRect();
});

beforeEach(() => {
  jest.clearAllMocks();
  isOnPremMock.mockReturnValue(false); // Grafana Cloud unless a test says otherwise
  hasPermission?.mockRestore();
  hasPermission = jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
  usePlugin.mockReturnValue({ component: undefined, isLoading: false });
  mockStored({ url: 'https://old.example.com' });
  updateSettings.mockImplementation(async (_id, data) => ({ ...data }) as never);
  respond({ message: 'ok' });
  HTMLElement.prototype.scrollIntoView = jest.fn();
});

describe('SchemaSettings', () => {
  describe('rendering', () => {
    it('renders every widget kind from the schema with accessible names', async () => {
      usePlugin.mockReturnValue({
        component: (props: object) => (
          <div>rules editor with {JSON.stringify('value' in props ? props.value : null)}</div>
        ),
        isLoading: false,
      });
      mockStored({
        url: 'https://old.example.com',
        authMode: 'apiKey',
        advancedRules: [{ name: 'a', expression: 'b' }],
      });
      await renderLoaded();

      expect(screen.getByRole('textbox', { name: /service url/i })).toHaveValue('https://old.example.com'); // text
      expect(screen.getByText('Connection status')).toBeInTheDocument(); // status
      expect(screen.getByRole('combobox', { name: /region/i })).toHaveValue('Europe (West)'); // select + default
      expect(screen.getByRole('radio', { name: /api key/i })).toBeChecked(); // radio
      expect(screen.getByRole('textbox', { name: /request timeout/i })).toHaveValue('30s'); // duration + default
      expect(screen.getByRole('slider')).toBeInTheDocument(); // slider
      expect(screen.getByRole('switch', { name: /send usage telemetry/i })).not.toBeChecked(); // switch
      expect(screen.getByLabelText('picker for prometheus')).toBeInTheDocument(); // datasource picker
      expect(screen.getByRole('textbox', { name: /notes/i })).toBeInTheDocument(); // textarea
      expect(screen.getByLabelText('API key', { selector: '#settings-input-apiKey' })).toBeInTheDocument(); // secret

      await openAdvanced();
      expect(screen.getByRole('group', { name: 'Custom headers' })).toBeInTheDocument(); // kv-list
      expect(screen.getByLabelText('code editor')).toBeInTheDocument(); // code
      expect(screen.getByText(/rules editor with/)).toHaveTextContent('"expression":"b"'); // escape
    });

    it('renders number and multi-select widgets', async () => {
      mockStored({});
      setup({ item: fixtures.llmNested() });
      await screen.findByRole('combobox', { name: /provider/i });
      await userOpen('Limits');
      expect(screen.getByRole('combobox', { name: /enabled models/i })).toBeInTheDocument();
      expect(screen.getByRole('combobox', { name: /stop words/i })).toBeInTheDocument();
    });

    it('renders sections with headings and opens the collapsed one on demand', async () => {
      await renderLoaded();
      expect(screen.getByRole('heading', { name: 'Connection' })).toBeInTheDocument();
      expect(screen.getByRole('heading', { name: 'Authentication' })).toBeInTheDocument();
      const toggle = screen.getByRole('button', { name: 'Advanced' });
      expect(toggle).toHaveAttribute('aria-expanded', 'false');
      expect(screen.queryByLabelText('code editor')).not.toBeInTheDocument();
      await userOpen('Advanced');
      expect(toggle).toHaveAttribute('aria-expanded', 'true');
      expect(screen.getByLabelText('code editor')).toBeInTheDocument();
    });

    it('shows the description of a field and associates it with the control', async () => {
      await renderLoaded();
      expect(screen.getByRole('textbox', { name: /service url/i })).toHaveAccessibleDescription(
        /base url of the backing service/i
      );
    });

    it('shows a loading state, then the form', async () => {
      setup();
      expect(screen.getByText('Loading settings…')).toBeInTheDocument();
      expect(await screen.findByRole('textbox', { name: /service url/i })).toBeInTheDocument();
    });

    it('shows an error with a retry when loading fails', async () => {
      getSettings.mockRejectedValueOnce(new Error('boom'));
      const { user } = setup();
      expect(await screen.findByText('Settings could not be loaded')).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: 'Try again' }));
      expect(await screen.findByRole('textbox', { name: /service url/i })).toBeInTheDocument();
    });

    it.each([
      ['an access denied', { status: 403, data: { message: 'Permission denied' } }, /do not have access/],
      [
        'a plugin that is not installed',
        new Error('Unknown Plugin', { cause: { status: 404, data: {} } }),
        /not installed/,
      ],
      [
        'a server error',
        new Error('Unknown Plugin', { cause: { status: 500, data: { message: 'database is down' } } }),
        /database is down/,
      ],
    ])('explains %s and offers a retry', async (_name, failure, message) => {
      getSettings.mockRejectedValueOnce(failure);
      const { user } = setup();
      const alert = await screen.findByRole('alert', { name: 'Settings could not be loaded' });
      expect(alert).toHaveTextContent(message);
      expect(screen.queryByRole('textbox', { name: /service url/i })).not.toBeInTheDocument();
      await user.click(within(alert).getByRole('button', { name: 'Try again' }));
      expect(await screen.findByRole('textbox', { name: /service url/i })).toBeInTheDocument();
      expect(getSettings).toHaveBeenCalledTimes(2);
    });

    it('shows an empty state for a schema without usable fields and loads nothing', () => {
      setup({ item: { pluginId: PLUGIN_ID, name: 'x', placement: {}, schema: { spec: { properties: {} } } } });
      expect(screen.getByText('Nothing to configure')).toBeInTheDocument();
      expect(getSettings).not.toHaveBeenCalled();
    });
  });

  describe('editing widgets', () => {
    const item = {
      pluginId: PLUGIN_ID,
      name: 'Widgets',
      placement: {},
      schema: {
        spec: {
          properties: {
            port: { type: 'integer', title: 'Port', minimum: 1, maximum: 65535 },
            level: {
              type: 'string',
              title: 'Level',
              oneOf: [
                { const: 'info', title: 'Info' },
                { const: 'debug', title: 'Debug' },
              ],
            },
            tags: { type: 'array', title: 'Tags', items: { type: 'string', enum: ['a', 'b', 'c'] } },
            headers: { type: 'object', title: 'Headers', additionalProperties: { type: 'string' } },
            verbose: { type: 'boolean', title: 'Verbose' },
          },
        },
      },
    };

    async function renderWidgets(stored: Record<string, unknown> = {}) {
      mockStored(stored);
      const result = setup({ item });
      await screen.findByRole('spinbutton', { name: 'Port' });
      return result;
    }

    it('writes numbers as numbers and removes a cleared optional number', async () => {
      const { user } = await renderWidgets({ port: 8080 });
      const port = screen.getByRole('spinbutton', { name: 'Port' });
      expect(port).toHaveValue(8080);
      await user.clear(port);
      await user.type(port, '9090');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
      expect(lastPayload().jsonData).toEqual({ port: 9090 });

      await user.clear(screen.getByRole('spinbutton', { name: 'Port' }));
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(2));
      expect(lastPayload().jsonData).toEqual({});
    });

    it('rejects an out of range number on the client', async () => {
      const { user } = await renderWidgets();
      await user.type(screen.getByRole('spinbutton', { name: 'Port' }), '70000');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      expect(await screen.findByText('Must be at most 65535')).toBeInTheDocument();
      expect(updateSettings).not.toHaveBeenCalled();
    });

    it('selects an option by its label and stores its value', async () => {
      const { user } = await renderWidgets();
      await user.click(screen.getByRole('combobox', { name: 'Level' }));
      await user.click(await screen.findByRole('option', { name: /Debug/ }));
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(lastPayload().jsonData).toEqual({ level: 'debug' });
    });

    it('stores a multi-select as an array of values', async () => {
      const { user } = await renderWidgets({ tags: ['a'] });
      await user.click(screen.getByRole('combobox', { name: 'Tags' }));
      await user.click(await screen.findByRole('option', { name: /^c/ }));
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(lastPayload().jsonData).toEqual({ tags: ['a', 'c'] });
    });

    it('edits a key value list: add, rename, remove', async () => {
      const { user } = await renderWidgets({ headers: { 'X-Org': '1', 'X-Old': 'x' } });
      await user.click(screen.getByRole('button', { name: 'Remove entry 2' }));
      await user.click(screen.getByRole('button', { name: 'Add entry' }));
      await user.type(screen.getByRole('textbox', { name: 'Headers name 2' }), 'X-New');
      await user.type(screen.getByRole('textbox', { name: 'Headers value 2' }), 'yes');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(lastPayload().jsonData).toEqual({ headers: { 'X-Org': '1', 'X-New': 'yes' } });
    });

    it('toggles a switch and saves false explicitly', async () => {
      const { user } = await renderWidgets({ verbose: true });
      await user.click(screen.getByRole('switch', { name: 'Verbose' }));
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(lastPayload().jsonData).toEqual({ verbose: false });
    });
  });

  describe('accessibility', () => {
    const kinds = {
      text: { type: 'string' },
      duration: { type: 'string', format: 'duration' },
      textarea: { type: 'string', 'x-grafana-widget': 'textarea' },
      number: { type: 'integer' },
      slider: { type: 'integer', minimum: 0, maximum: 10, 'x-grafana-widget': 'slider' },
      toggle: { type: 'boolean' },
      select: {
        type: 'string',
        oneOf: [
          { const: 'a', title: 'Alpha' },
          { const: 'b', title: 'Beta' },
        ],
        'x-grafana-widget': 'select',
      },
      multi: { type: 'array', items: { type: 'string', enum: ['a', 'b'] } },
      source: { type: 'string', 'x-grafana-widget': 'datasource-picker' },
      secret: { type: 'string', writeOnly: true },
      headers: { type: 'object', additionalProperties: { type: 'string' } },
      code: { type: 'string', 'x-grafana-widget': 'code' },
    };

    function itemWith(properties: Record<string, object>, required: string[] = []) {
      return {
        pluginId: PLUGIN_ID,
        name: 'A11y',
        placement: {},
        schema: {
          spec: {
            required,
            properties: Object.fromEntries(
              Object.entries(properties).map(([key, node]) => [
                key,
                { ...node, title: key, description: `About ${key}` },
              ])
            ),
          },
          secureValues: [{ key: 'secret' }],
        },
      };
    }

    it.each(Object.keys(kinds))('announces the description of %s with the control', async (key) => {
      mockStored({});
      setup({ item: itemWith(kinds) });
      await screen.findByText('About text');
      expect(document.getElementById(`settings-input-${key}`)).toHaveAccessibleDescription(`About ${key}`);
    });

    it('announces the description of a radio group on the group and on each radio', async () => {
      mockStored({});
      setup({
        item: itemWith({
          mode: {
            type: 'string',
            oneOf: [
              { const: 'a', title: 'Alpha' },
              { const: 'b', title: 'Beta' },
            ],
            'x-grafana-widget': 'radio',
          },
        }),
      });
      const group = await screen.findByRole('group', { name: 'mode' });
      expect(group).toHaveAccessibleDescription('About mode');
      expect(screen.getByRole('radio', { name: 'Alpha' })).toHaveAccessibleDescription('About mode');
    });

    it('includes the field error in the description and keeps one alert for the whole save', async () => {
      updateSettings.mockRejectedValueOnce({
        status: 422,
        data: { message: 'Invalid settings', errors: [{ path: 'jsonData.url', message: 'host is not reachable' }] },
      });
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await screen.findByText('host is not reachable');
      expect(screen.getAllByRole('alert')).toHaveLength(1);
      expect(screen.getByRole('textbox', { name: /service url/i })).toHaveAccessibleDescription(
        /Base URL of the backing service.*host is not reachable/
      );
    });

    it('keeps the asterisk of a required field out of its name and marks the control required', async () => {
      await renderLoaded();
      const url = screen.getByRole('textbox', { name: 'Service URL' });
      expect(url).toHaveAttribute('aria-required', 'true');
      expect(screen.getByText('*')).toHaveAttribute('aria-hidden', 'true');
    });

    it('marks a required select and slider required too', async () => {
      mockStored({});
      setup({ item: itemWith({ select: kinds.select, slider: kinds.slider }, ['select', 'slider']) });
      await screen.findByText('About select');
      expect(document.getElementById('settings-input-select')).toHaveAttribute('aria-required', 'true');
      expect(document.getElementById('settings-input-slider')).toHaveAttribute('aria-required', 'true');
    });

    it('only points a label at controls that can be labelled', async () => {
      mockStored({});
      setup({ item: itemWith({ ...kinds, status: { type: 'string', 'x-grafana-widget': 'status' } }) });
      await screen.findByText('About text');
      for (const key of ['text', 'toggle', 'select', 'multi', 'secret', 'slider']) {
        expect(document.querySelector(`label[for="settings-input-${key}"]`)).not.toBeNull();
      }
      for (const key of ['status', 'headers', 'code']) {
        expect(document.querySelector(`label[for="settings-input-${key}"]`)).toBeNull();
      }
      expect(screen.getByRole('group', { name: 'headers' })).toBeInTheDocument();
    });

    it('does not point a label at the escape widget', async () => {
      await renderLoaded();
      expect(document.querySelector('label[for="settings-input-advancedRules"]')).toBeNull();
    });

    it('swaps radio buttons for a select when there are many or long options', async () => {
      mockStored({});
      const options = ['One', 'Two', 'Three', 'Four'].map((title) => ({ const: title.toLowerCase(), title }));
      setup({
        item: itemWith({
          many: { type: 'string', oneOf: options, 'x-grafana-widget': 'radio' },
          long: {
            type: 'string',
            oneOf: [
              { const: 'a', title: 'OpenAI compatible endpoint' },
              { const: 'b', title: 'Azure OpenAI service' },
            ],
            'x-grafana-widget': 'radio',
          },
          few: {
            type: 'string',
            oneOf: [
              { const: 'a', title: 'Yes' },
              { const: 'b', title: 'No' },
            ],
            'x-grafana-widget': 'radio',
          },
        }),
      });
      await screen.findByText('About many');
      expect(screen.getByRole('combobox', { name: 'many' })).toBeInTheDocument();
      expect(screen.getByRole('combobox', { name: 'long' })).toBeInTheDocument();
      expect(screen.getByRole('radio', { name: 'Yes' })).toBeInTheDocument();
      expect(screen.getAllByRole('radio')).toHaveLength(2);
    });

    it('does not point aria-controls at a body that is not rendered', async () => {
      const { user } = await renderLoaded();
      const toggle = screen.getByRole('button', { name: 'Advanced' });
      expect(toggle).not.toHaveAttribute('aria-controls');
      await user.click(toggle);
      const controlled = toggle.getAttribute('aria-controls');
      expect(controlled).toBeTruthy();
      expect(document.getElementById(controlled!)).not.toBeNull();
    });

    it('omits the section heading when a single field has the same title', async () => {
      mockStored({});
      setup({
        item: {
          pluginId: PLUGIN_ID,
          name: 'Dedupe',
          placement: {},
          schema: {
            spec: {
              'x-grafana-sections': [
                { id: 'notes', title: 'Notes', description: 'Free text' },
                { id: 'two', title: 'Two fields' },
              ],
              properties: {
                notes: { type: 'string', title: 'notes', 'x-grafana-section': 'notes' },
                a: { type: 'string', title: 'Same', 'x-grafana-section': 'two' },
                b: { type: 'string', title: 'Other', 'x-grafana-section': 'two' },
              },
            },
          },
        },
      });
      await screen.findByRole('textbox', { name: 'notes' });
      expect(screen.queryByRole('heading', { name: 'Notes' })).not.toBeInTheDocument();
      expect(screen.getByText('Free text')).toBeInTheDocument();
      expect(screen.getByRole('heading', { name: 'Two fields' })).toBeInTheDocument();
    });

    it('shows the unsaved state as a visible dot and text in the footer', async () => {
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      expect(screen.getByRole('status')).toHaveTextContent('Unsaved changes');
    });
  });

  describe('reload hint', () => {
    const reloadItem = (reloadFlags: boolean[]) => ({
      pluginId: PLUGIN_ID,
      name: 'Reload',
      placement: {},
      schema: {
        spec: {
          properties: Object.fromEntries(
            reloadFlags.map((reload, i) => [
              `field${i}`,
              { type: 'string', title: `Field ${i}`, ...(reload ? { 'x-grafana-reload': true } : {}) },
            ])
          ),
        },
      },
    });

    it('says it once at the top when every field needs a reload', async () => {
      mockStored({});
      setup({ item: reloadItem([true, true, true]) });
      await screen.findByRole('textbox', { name: 'Field 0' });
      expect(screen.getAllByText('Changes to these settings take effect after the page is reloaded.')).toHaveLength(1);
      expect(screen.queryByText('Takes effect after the page is reloaded.')).not.toBeInTheDocument();
    });

    it('keeps the per-field hint when only some fields need a reload', async () => {
      mockStored({});
      setup({ item: reloadItem([true, false, true]) });
      await screen.findByRole('textbox', { name: 'Field 0' });
      expect(screen.getAllByText('Takes effect after the page is reloaded.')).toHaveLength(2);
      expect(screen.queryByText(/Changes to these settings take effect/)).not.toBeInTheDocument();
    });
  });

  describe('locks on every widget', () => {
    it('shows a locked slider as a disabled number, not as a draggable slider', async () => {
      mockStored({ url: 'https://a.b', maxRetries: 7 });
      hasPermission.mockReturnValue(false);
      const item = fixtures.reference();
      const spec = item.schema.spec;
      const retries = (spec.properties as Record<string, Record<string, unknown>>).maxRetries;
      retries['x-grafana-requires'] = 'plugins:write';
      setup({ item });
      const input = await screen.findByRole('spinbutton', { name: /retries/i });
      expect(input).toBeDisabled();
      expect(input).toHaveValue(7);
      expect(screen.queryByRole('slider')).not.toBeInTheDocument();
      expect(screen.getByText(/you need the plugins:write permission/i)).toBeInTheDocument();
    });

    it('locks the plugin supplied control through a disabled fieldset', async () => {
      hasPermission.mockImplementation((action) => action !== 'plugins:write');
      const item = fixtures.reference();
      (item.schema.spec.properties as Record<string, Record<string, unknown>>).advancedRules['x-grafana-requires'] =
        'plugins:write';
      usePlugin.mockReturnValue({ component: () => <input aria-label="plugin input" />, isLoading: false });
      const { user } = setup({ item });
      await screen.findByRole('textbox', { name: /service url/i });
      await user.click(screen.getByRole('button', { name: 'Advanced' }));
      expect(screen.getByLabelText('plugin input')).toBeDisabled();
    });
  });

  describe('focus', () => {
    it('moves focus to the first field after Discard instead of dropping it to the page', async () => {
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      await user.click(screen.getByRole('button', { name: 'Discard changes' }));
      await waitFor(() => expect(screen.getByRole('textbox', { name: /service url/i })).toHaveFocus());
    });

    it('moves focus to the new secret input after Reset, and back to Reset after Keep', async () => {
      mockStored({ url: 'https://a.b', authMode: 'apiKey' }, { apiKey: true });
      const { user } = await renderLoaded();
      await user.click(screen.getByRole('button', { name: 'Reset' }));
      await waitFor(() =>
        expect(screen.getByLabelText('API key', { selector: '#settings-input-apiKey' })).toHaveFocus()
      );
      await user.click(screen.getByRole('button', { name: 'Keep current value' }));
      await waitFor(() => expect(screen.getByRole('button', { name: 'Reset' })).toHaveFocus());
    });
  });

  describe('unusable schemas', () => {
    it('says the schema could not be used when problems left no field, instead of the empty state', () => {
      setup({
        item: {
          pluginId: PLUGIN_ID,
          name: 'x',
          placement: {},
          schema: { spec: { properties: { a: { $ref: '#/definitions/a' } } } },
        },
      });
      expect(screen.getByText('The settings schema of this plugin could not be used')).toBeInTheDocument();
      expect(screen.queryByText('Nothing to configure')).not.toBeInTheDocument();
      expect(getSettings).not.toHaveBeenCalled();
    });
  });

  describe('hostile names', () => {
    it('saves a field named __proto__ with its value and pollutes nothing', async () => {
      const properties = JSON.parse('{"constructor":{"type":"string","title":"Constructor"}}');
      Object.defineProperty(properties, '__proto__', {
        value: { type: 'string', title: 'Proto' },
        enumerable: true,
      });
      mockStored(JSON.parse('{"__proto__":"stored"}'));
      const { user } = setup({
        item: { pluginId: PLUGIN_ID, name: 'x', placement: {}, schema: { spec: { properties } } },
      });
      const proto = await screen.findByRole('textbox', { name: 'Proto' });
      expect(proto).toHaveValue('stored');
      await user.type(proto, '!');
      await user.type(screen.getByRole('textbox', { name: 'Constructor' }), 'c');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());

      const jsonData = lastPayload().jsonData;
      expect(Object.hasOwn(jsonData, '__proto__')).toBe(true);
      expect(JSON.stringify(jsonData)).toBe('{"__proto__":"stored!","constructor":"c"}');
      expect(Object.getPrototypeOf(jsonData)).toBe(Object.prototype);
      expect(Object.prototype).not.toHaveProperty('constructor', 'c');
      expect(Object.keys(Object.prototype)).toEqual([]);
    });
  });

  describe('conditional fields', () => {
    it('shows a field only while its when condition holds', async () => {
      const { user } = await renderLoaded();
      expect(screen.queryByRole('textbox', { name: /username/i })).not.toBeInTheDocument();

      await user.click(screen.getByRole('radio', { name: /basic auth/i }));
      expect(screen.getByRole('textbox', { name: /username/i })).toBeInTheDocument();

      await user.click(screen.getByRole('radio', { name: /^none/i }));
      expect(screen.queryByRole('textbox', { name: /username/i })).not.toBeInTheDocument();
    });

    it('does not save the value of a field that is hidden', async () => {
      mockStored({ url: 'https://a.b', authMode: 'basic', username: 'admin' });
      const { user } = await renderLoaded();
      await user.click(screen.getByRole('radio', { name: /^none/i }));
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(lastPayload().jsonData).toMatchObject({ authMode: 'none', username: 'admin' });
    });
  });

  describe('saving', () => {
    it('sends the stored jsonData with the edits overlaid, defaults and unknown keys included', async () => {
      mockStored({ url: 'https://old.example.com', provisioned: { keep: 'me' }, notes: 'old' });
      const { user } = await renderLoaded();

      const url = screen.getByRole('textbox', { name: /service url/i });
      await user.clear(url);
      await user.type(url, 'https://new.example.com');
      await user.clear(screen.getByRole('textbox', { name: /notes/i }));
      await user.click(screen.getByRole('button', { name: 'Save' }));

      await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
      expect(updateSettings).toHaveBeenCalledWith(PLUGIN_ID, {
        enabled: true,
        pinned: true,
        jsonData: {
          url: 'https://new.example.com',
          provisioned: { keep: 'me' },
          region: 'eu-west',
          authMode: 'none',
          timeout: '30s',
          maxRetries: 2,
        },
        secureJsonData: {},
      });
    });

    it('confirms inline in the footer, announces it politely and clears it on the next edit', async () => {
      const { user } = await renderLoaded();
      const notes = screen.getByRole('textbox', { name: /notes/i });
      await user.type(notes, 'hello');
      expect(screen.getByText('Unsaved changes')).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: 'Save' }));

      const saved = await screen.findByText('Saved');
      expect(saved.closest('[role="status"]')).toHaveAttribute('aria-live', 'polite');
      expect(screen.queryByText('Unsaved changes')).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();

      await user.type(screen.getByRole('textbox', { name: /notes/i }), '!');
      expect(screen.queryByText('Saved')).not.toBeInTheDocument();
      expect(screen.getByText('Unsaved changes')).toBeInTheDocument();
    });

    it('does not claim to be saved when saving fails', async () => {
      updateSettings.mockRejectedValueOnce({ status: 500, data: { message: 'database is down' } });
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await screen.findByText('database is down');
      expect(screen.queryByText('Saved')).not.toBeInTheDocument();
      expect(screen.getByText('Unsaved changes')).toBeInTheDocument();
    });

    it('writes a stored numeric string back as a number', async () => {
      mockStored({ url: 'https://a.b', maxRetries: '4' });
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(lastPayload().jsonData.maxRetries).toBe(4);
    });

    it('validates on the client first and does not call the API', async () => {
      mockStored({ url: 'https://old.example.com' });
      const { user } = await renderLoaded();
      await user.clear(screen.getByRole('textbox', { name: /service url/i }));
      await user.click(screen.getByRole('button', { name: 'Save' }));

      expect(updateSettings).not.toHaveBeenCalled();
      expect(await screen.findByText('This field is required')).toBeInTheDocument();
      expect(screen.getByRole('alert', { name: 'Some settings need your attention' })).toBeInTheDocument();
      await waitFor(() => expect(screen.getByRole('textbox', { name: /service url/i })).toHaveFocus());
    });

    it('clears a field error as soon as the field is edited', async () => {
      const { user } = await renderLoaded();
      const url = screen.getByRole('textbox', { name: /service url/i });
      await user.clear(url);
      await user.click(screen.getByRole('button', { name: 'Save' }));
      expect(await screen.findByText('This field is required')).toBeInTheDocument();
      await user.type(url, 'https://a.b');
      expect(screen.queryByText('This field is required')).not.toBeInTheDocument();
    });

    it('maps a 422 from the server onto the right field', async () => {
      updateSettings.mockRejectedValueOnce({
        status: 422,
        data: {
          message: 'Invalid settings',
          errors: [
            { path: 'jsonData.url', message: 'host is not reachable' },
            { path: 'jsonData.somethingHidden', message: 'not a thing' },
          ],
        },
      });
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      await user.click(screen.getByRole('button', { name: 'Save' }));

      const url = screen.getByRole('textbox', { name: /service url/i });
      expect(await screen.findByText('host is not reachable')).toBeInTheDocument();
      expect(url).toBeInvalid();
      expect(url).toHaveAccessibleDescription(/host is not reachable/);
      expect(screen.getByText('Invalid settings')).toBeInTheDocument();
      expect(screen.getByText('jsonData.somethingHidden: not a thing')).toBeInTheDocument();
      // the notes field has no error
      expect(screen.getByRole('textbox', { name: /notes/i })).toBeValid();
      // the edit is kept and can be retried
      expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
    });

    it('shows a generic failure when the server fails without field errors', async () => {
      updateSettings.mockRejectedValueOnce({ status: 500, data: { message: 'database is down' } });
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      expect(await screen.findByText('database is down')).toBeInTheDocument();
    });

    it('discards edits', async () => {
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'typed');
      await user.click(screen.getByRole('button', { name: 'Discard changes' }));
      expect(screen.getByRole('textbox', { name: /notes/i })).toHaveValue('');
      expect(screen.queryByText('Unsaved changes')).not.toBeInTheDocument();
    });

    it('offers a reload after saving a field that needs one, without forcing it', async () => {
      const { user } = await renderLoaded();
      const timeout = screen.getByRole('textbox', { name: /request timeout/i });
      await user.clear(timeout);
      await user.type(timeout, '1m');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      expect(await screen.findByText('Reload to apply')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Reload page' })).toBeInTheDocument();
    });

    it('does not offer a reload when only other fields changed', async () => {
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(screen.queryByText('Reload to apply')).not.toBeInTheDocument();
    });

    it('runs the post save check after saving and reports the result', async () => {
      respondOnce({ message: 'service answered' });
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      await user.click(screen.getByRole('button', { name: 'Save' }));

      expect(await screen.findByText('Test connection succeeded')).toBeInTheDocument();
      expect(screen.getByText('service answered')).toBeInTheDocument();
      expect(fetchMock).toHaveBeenCalledTimes(1);
      expect(updateSettings.mock.invocationCallOrder[0]).toBeLessThan(fetchMock.mock.invocationCallOrder[0]);
    });

    it('reports a failing post save check without undoing the save', async () => {
      failOnce({ status: 400, data: { message: 'url is missing' } });
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      expect(await screen.findByText('Test connection failed')).toBeInTheDocument();
      expect(screen.getByText('url is missing')).toBeInTheDocument();
      expect(await screen.findByText('Saved')).toBeInTheDocument();
    });
  });

  describe('secrets', () => {
    beforeEach(() => {
      mockStored({ url: 'https://a.b', authMode: 'apiKey' }, { apiKey: true });
    });

    it('shows a configured secret as such and has no way to read it', async () => {
      const { container } = await renderLoaded();
      const secret = screen.getByLabelText('API key', { selector: '#settings-input-apiKey' });
      expect(secret).toBeDisabled();
      expect(secret).toHaveValue('configured');
      expect(within(container).getByRole('button', { name: 'Reset' })).toBeInTheDocument();
    });

    it('does not send a secret that was not typed', async () => {
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(lastPayload().secureJsonData).toEqual({});
      expect(lastPayload().jsonData).not.toHaveProperty('apiKey');
    });

    it('sends a new secret only as secureJsonData and never in jsonData, URLs or the DOM text', async () => {
      const { user, container } = await renderLoaded();
      await user.click(screen.getByRole('button', { name: 'Reset' }));
      const input = screen.getByLabelText('API key', { selector: '#settings-input-apiKey' });
      expect(input).toHaveAttribute('type', 'password');
      await user.type(input, 'REPLACE_ME');
      await user.click(screen.getByRole('button', { name: 'Save' }));

      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(lastPayload().secureJsonData).toEqual({ apiKey: 'REPLACE_ME' });
      expect(JSON.stringify(lastPayload().jsonData)).not.toContain('REPLACE_ME');
      expect(locationService.getLocation().search + locationService.getLocation().hash).not.toContain('REPLACE_ME');
      await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled());
      expect(container.textContent).not.toContain('REPLACE_ME');
      // after saving the secret is configured again and masked
      expect(screen.getByLabelText('API key', { selector: '#settings-input-apiKey' })).toHaveValue('configured');
    });

    it('removes an optional secret on reset with an empty value, and can undo the reset', async () => {
      const { user } = await renderLoaded();
      await user.click(screen.getByRole('button', { name: 'Reset' }));
      expect(screen.getByText(/removed when you save/i)).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: 'Keep current value' }));
      expect(screen.getByRole('button', { name: 'Reset' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();

      await user.click(screen.getByRole('button', { name: 'Reset' }));
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(lastPayload().secureJsonData).toEqual({ apiKey: '' });
    });

    it('forces a required secret to be replaced after reset', async () => {
      mockStored({ provider: 'openai' }, { apiKey: true });
      const { user } = setup({ item: fixtures.llmNested() });
      await screen.findByRole('combobox', { name: /provider/i });
      await user.click(screen.getByRole('button', { name: 'Reset' }));
      expect(screen.getByText(/Enter a new value/)).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: 'Save' }));
      expect(await screen.findByText('This field is required')).toBeInTheDocument();
      expect(updateSettings).not.toHaveBeenCalled();
    });
  });

  describe('managed fields', () => {
    it('locks a cloud managed field and explains why', async () => {
      await renderLoaded();
      const toggle = screen.getByRole('switch', { name: /send usage telemetry/i });
      expect(toggle).toBeDisabled();
      expect(screen.getByText('Managed by Grafana Cloud')).toBeInTheDocument();
      expect(toggle).toHaveAccessibleDescription(/grafana cloud sets this value/i);
    });

    it('marks a cloud-optional field but keeps it editable', async () => {
      await renderLoaded();
      expect(screen.getByText('Set by Grafana Cloud')).toBeInTheDocument();
      expect(screen.getByRole('combobox', { name: /region/i })).toBeEnabled();
    });

    it('never writes a locked field', async () => {
      mockStored({ url: 'https://a.b' });
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(lastPayload().jsonData).not.toHaveProperty('enableTelemetry');
    });
  });

  describe('managed fields on-prem', () => {
    beforeEach(() => {
      isOnPremMock.mockReturnValue(true);
    });

    it('treats cloud and cloud-optional fields as ordinary editable fields without badges', async () => {
      await renderLoaded();
      expect(screen.getByRole('switch', { name: /send usage telemetry/i })).toBeEnabled();
      expect(screen.getByRole('combobox', { name: /region/i })).toBeEnabled();
      expect(screen.queryByText('Managed by Grafana Cloud')).not.toBeInTheDocument();
      expect(screen.queryByText('Set by Grafana Cloud')).not.toBeInTheDocument();
      expect(screen.queryByText(/grafana cloud sets this value/i)).not.toBeInTheDocument();
    });

    it('saves a field that is locked on Grafana Cloud', async () => {
      const { user } = await renderLoaded();
      await user.click(screen.getByRole('switch', { name: /send usage telemetry/i }));
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(lastPayload().jsonData.enableTelemetry).toBe(true);
    });
  });

  describe('permissions', () => {
    it('makes a field read only without the required RBAC action', async () => {
      hasPermission.mockImplementation((action) => action !== 'plugins:write');
      mockStored({ url: 'https://a.b', authMode: 'apiKey' }, { apiKey: true });
      await renderLoaded();
      expect(hasPermission).toHaveBeenCalledWith('plugins:write');
      const secret = screen.getByLabelText('API key', { selector: '#settings-input-apiKey' });
      expect(secret).toBeDisabled();
      expect(screen.getByText(/you need the plugins:write permission/i)).toBeInTheDocument();
      expect(screen.getByRole('textbox', { name: /service url/i })).toBeEnabled();
    });

    it('lets users with the permission edit the field', async () => {
      mockStored({ url: 'https://a.b', authMode: 'apiKey' }, { apiKey: false });
      await renderLoaded();
      expect(screen.getByLabelText('API key', { selector: '#settings-input-apiKey' })).toBeEnabled();
      expect(screen.queryByText(/you need the/i)).not.toBeInTheDocument();
    });
  });

  describe('actions', () => {
    it('calls the plugin resource and shows the result in the status field', async () => {
      respondOnce({ message: 'Connected' });
      const { user } = await renderLoaded();
      expect(screen.getByText('Not checked yet')).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: 'Test connection' }));

      expect(fetchMock).toHaveBeenCalledWith(
        expect.objectContaining({ url: `/api/plugins/${PLUGIN_ID}/resources/health-check`, method: 'GET' })
      );
      expect(await screen.findByText('Succeeded: Connected')).toBeInTheDocument();
      expect(screen.queryByText('Not checked yet')).not.toBeInTheDocument();
    });

    it('shows a failure with the message from the server', async () => {
      failOnce({ status: 400, data: { message: 'url is missing' } });
      const { user } = await renderLoaded();
      await user.click(screen.getByRole('button', { name: 'Test connection' }));
      expect(await screen.findByText('Failed: url is missing')).toBeInTheDocument();
    });

    it('says when the check ran against the saved settings while there are unsaved edits', async () => {
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      await user.click(screen.getByRole('button', { name: 'Test connection' }));
      expect(await screen.findByText(/checked against the saved settings/)).toBeInTheDocument();
    });

    it('shows the result inline when the schema has no status field', async () => {
      const item = fixtures.reference();
      delete (item.schema.spec.properties as Record<string, unknown>).connectionStatus;
      const { user } = await renderLoaded({ item });
      await user.click(screen.getByRole('button', { name: 'Test connection' }));
      expect(await screen.findByText('Succeeded: ok')).toBeInTheDocument();
    });
  });

  describe('escape hatch', () => {
    it('hosts the exposed component and passes value and onChange', async () => {
      const Rules = jest.fn(({ onChange }: { onChange: (v: unknown) => void }) => (
        <button onClick={() => onChange([{ name: 'n', expression: 'e' }])}>edit rules</button>
      ));
      usePlugin.mockReturnValue({ component: Rules as never, isLoading: false });
      const { user } = await renderLoaded();
      await openAdvanced();
      expect(usePlugin).toHaveBeenCalledWith('grafana-pocsettings-app/advanced-rules-editor/v1');

      await user.click(screen.getByRole('button', { name: 'edit rules' }));
      await user.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(updateSettings).toHaveBeenCalled());
      expect(lastPayload().jsonData.advancedRules).toEqual([{ name: 'n', expression: 'e' }]);
    });

    it('contains a crash in plugin code and keeps the rest of the form working', async () => {
      const consoleError = jest.spyOn(console, 'error').mockImplementation(() => {});
      const Crashing = () => {
        throw new Error('plugin bug');
      };
      usePlugin.mockReturnValue({ component: Crashing as never, isLoading: false });
      const { user } = await renderLoaded();
      await openAdvanced();
      expect(await screen.findByText(/stopped working/)).toBeInTheDocument();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'still works');
      expect(screen.getByRole('textbox', { name: /notes/i })).toHaveValue('still works');
      consoleError.mockRestore();
    });

    it('says so when the exposed component is not available', async () => {
      await renderLoaded();
      await openAdvanced();
      expect(screen.getByText(/not available/)).toBeInTheDocument();
    });
  });

  describe('unsaved changes prompt', () => {
    it('blocks navigation while the form is dirty and lets the user stay', async () => {
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');

      act(() => locationService.push('/somewhere-else'));

      expect(await screen.findByText('Leave page?')).toBeInTheDocument();
      expect(locationService.getLocation().pathname).toContain('/admin/plugin-settings');
      await user.click(screen.getByRole('button', { name: 'Continue editing' }));
      expect(screen.queryByText('Leave page?')).not.toBeInTheDocument();
      expect(screen.getByRole('textbox', { name: /notes/i })).toHaveValue('x');
    });

    it('lets the user leave without a prompt when nothing changed', async () => {
      await renderLoaded();
      act(() => locationService.push('/somewhere-else'));
      expect(locationService.getLocation().pathname).toBe('/somewhere-else');
      expect(screen.queryByText('Leave page?')).not.toBeInTheDocument();
    });
  });

  describe('keyboard', () => {
    it('saves on Enter in a text input without a native form submission', async () => {
      const nativeSubmits: boolean[] = [];
      const listener = (e: Event) => nativeSubmits.push(e.defaultPrevented);
      document.addEventListener('submit', listener);
      try {
        const { user } = await renderLoaded();
        const url = screen.getByRole('textbox', { name: /service url/i });
        await user.type(url, '/v2{Enter}');
        await waitFor(() => expect(updateSettings).toHaveBeenCalledTimes(1));
        expect(lastPayload().jsonData.url).toBe('https://old.example.com/v2');
        // React handled it and cancelled the browser default, so the page does not reload
        expect(nativeSubmits).toEqual([true]);
      } finally {
        document.removeEventListener('submit', listener);
      }
    });

    it('does nothing on Enter when there are no changes', async () => {
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /service url/i }), '{Enter}');
      expect(updateSettings).not.toHaveBeenCalled();
    });

    it('tabs from a radio group to the secret Reset button and on to the next field', async () => {
      mockStored({ url: 'https://a.b', authMode: 'apiKey' }, { apiKey: true });
      const { user } = await renderLoaded();
      act(() => screen.getByRole('radio', { name: /api key/i }).focus());
      await user.tab();
      expect(screen.getByRole('button', { name: 'Reset' })).toHaveFocus();
      await user.tab();
      expect(screen.getByRole('textbox', { name: /request timeout/i })).toHaveFocus();
    });

    it('moves a radio selection with the arrow keys', async () => {
      const { user } = await renderLoaded();
      act(() => screen.getByRole('radio', { name: /^none/i }).focus());
      await user.keyboard('{ArrowDown}');
      expect(screen.getByRole('radio', { name: /api key/i })).toBeChecked();
    });

    it('ends the tab order in the footer: Save, then Discard', async () => {
      const { user } = await renderLoaded();
      await user.type(screen.getByRole('textbox', { name: /notes/i }), 'x');
      act(() => screen.getByRole('button', { name: 'Advanced' }).focus());
      await user.tab();
      expect(screen.getByRole('button', { name: 'Save' })).toHaveFocus();
      await user.tab();
      expect(screen.getByRole('button', { name: 'Discard changes' })).toHaveFocus();
    });

    it('keeps the error summary an alert and moves focus to the first invalid field', async () => {
      const { user } = await renderLoaded();
      await user.clear(screen.getByRole('textbox', { name: /service url/i }));
      await user.click(screen.getByRole('button', { name: 'Save' }));
      const alert = await screen.findByRole('alert', { name: 'Some settings need your attention' });
      expect(alert).toHaveTextContent('Service URL: This field is required');
      await waitFor(() => expect(screen.getByRole('textbox', { name: /service url/i })).toHaveFocus());
    });
  });

  describe('deep links', () => {
    it('opens the section, scrolls to the field and highlights it', async () => {
      await renderLoaded({ hash: '#queryTemplate' });
      const field = await waitFor(() => {
        const el = document.getElementById('settings-field-queryTemplate');
        expect(el).not.toBeNull();
        return el!;
      });
      expect(screen.getByRole('button', { name: 'Advanced' })).toHaveAttribute('aria-expanded', 'true');
      await waitFor(() => expect(HTMLElement.prototype.scrollIntoView).toHaveBeenCalled());
      expect(field.id).toBe('settings-field-queryTemplate');
    });

    it('highlights and focuses the field when the hash changes while the page is open', async () => {
      await renderLoaded();
      expect(HTMLElement.prototype.scrollIntoView).not.toHaveBeenCalled();

      const plainClass = document.getElementById('settings-field-url')!.className;
      act(() => locationService.push(`/admin/plugin-settings/${PLUGIN_ID}#region`));

      await waitFor(() => expect(HTMLElement.prototype.scrollIntoView).toHaveBeenCalledTimes(1));
      const field = document.getElementById('settings-field-region')!;
      await waitFor(() => expect(field.className).not.toBe(plainClass));
      await waitFor(() => expect(screen.getByRole('combobox', { name: /region/i })).toHaveFocus());
    });

    it('highlights a field that is only rendered after the settings finished loading', async () => {
      let release: (value: never) => void = () => {};
      getSettings.mockReturnValue(new Promise((resolve) => (release = resolve)));
      setup({ hash: '#timeout' });
      expect(screen.getByText('Loading settings…')).toBeInTheDocument();
      expect(HTMLElement.prototype.scrollIntoView).not.toHaveBeenCalled();

      release({ enabled: true, pinned: false, jsonData: { url: 'https://a.b' }, secureJsonFields: {} } as never);

      await waitFor(() => expect(HTMLElement.prototype.scrollIntoView).toHaveBeenCalled());
      // emotion merges the highlight into the field's class, so an unhighlighted sibling is the baseline
      const plainClass = document.getElementById('settings-field-maxRetries')!.className;
      await waitFor(() => expect(document.getElementById('settings-field-timeout')!.className).not.toBe(plainClass));
    });

    it('anchors every visible field with its key as id', async () => {
      await renderLoaded();
      expect(document.getElementById('settings-field-url')).not.toBeNull();
      expect(document.getElementById('settings-field-region')).not.toBeNull();
    });

    it('ignores a hash that matches nothing', async () => {
      await renderLoaded({ hash: '#nothing' });
      expect(screen.getByRole('button', { name: 'Advanced' })).toHaveAttribute('aria-expanded', 'false');
    });
  });
});

async function userOpen(name: string) {
  const { default: userEvent } = await import('@testing-library/user-event');
  await userEvent.setup().click(screen.getByRole('button', { name }));
}

const openAdvanced = () => userOpen('Advanced');
