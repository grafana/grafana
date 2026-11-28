import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { render } from 'test/test-utils';

import { getPluginSettings, updateAppPluginSettings } from '@grafana/runtime';

import { loadAllSettingsSchemas } from '../hub/api';
import { fixtures } from '../schema/testUtils';
import { type SettingsSchemaItem } from '../types';

import { ImportDrawer } from './ImportDrawer';
import { bundleFileName, buildSettingsBundle, exportSettingsBundle } from './export';
import {
  BundleFormatError,
  formatSettingValue,
  importSettingsBundle,
  parseSettingsBundle,
  parseSettingsBundleText,
} from './import';
import { SETTINGS_BUNDLE_KIND, type SettingsBundle } from './types';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getPluginSettings: jest.fn(),
  updateAppPluginSettings: jest.fn(),
}));

jest.mock('../hub/api', () => ({ loadAllSettingsSchemas: jest.fn() }));

const getSettings = jest.mocked(getPluginSettings);
const updateSettings = jest.mocked(updateAppPluginSettings);
const loadSchemas = jest.mocked(loadAllSettingsSchemas);

const REFERENCE = 'grafana-pocsettings-app';
const SECOND = 'second-app';

const secondItem: SettingsSchemaItem = {
  pluginId: SECOND,
  name: 'Second',
  placement: {},
  schema: { spec: { type: 'object', properties: { endpoint: { type: 'string', title: 'Endpoint' } } } },
};

function stored(jsonData: Record<string, unknown>, secureJsonFields: Record<string, boolean> = {}) {
  return { enabled: true, pinned: false, jsonData, secureJsonFields };
}

function bundleOf(plugins: SettingsBundle['plugins']): SettingsBundle {
  return { kind: SETTINGS_BUNDLE_KIND, exportedAt: '2026-11-28T10:00:00.000Z', plugins };
}

function mockStored(byPlugin: Record<string, ReturnType<typeof stored> | Error>) {
  getSettings.mockImplementation(async (pluginId: string) => {
    const value = byPlugin[pluginId];
    if (!value || value instanceof Error) {
      throw value ?? new Error('Unknown Plugin');
    }
    // Only the fields the settings API returns matter here
    return JSON.parse(JSON.stringify(value));
  });
}

beforeEach(() => {
  jest.clearAllMocks();
  loadSchemas.mockResolvedValue([fixtures.reference(), secondItem]);
  updateSettings.mockImplementation((pluginId) => getSettings(pluginId));
});

describe('buildSettingsBundle', () => {
  it('keeps declared values and nothing else', () => {
    const bundle = buildSettingsBundle(
      [
        {
          item: { ...fixtures.reference(), version: '1.2.3' },
          settings: {
            jsonData: {
              url: 'https://a.example.com',
              timeout: '30s',
              notes: '',
              undeclared: 'x',
              connectionStatus: 'ok',
              enableTelemetry: true,
            },
            secureJsonFields: { apiKey: true },
          },
        },
      ],
      new Date('2026-11-28T10:00:00Z')
    );
    expect(bundle).toEqual({
      kind: SETTINGS_BUNDLE_KIND,
      exportedAt: '2026-11-28T10:00:00.000Z',
      plugins: {
        [REFERENCE]: {
          version: '1.2.3',
          jsonData: { url: 'https://a.example.com', timeout: '30s' },
          secrets: ['apiKey'],
        },
      },
    });
  });

  it('never exports a secret, even when the settings payload carries it', () => {
    const bundle = buildSettingsBundle(
      [
        {
          item: fixtures.reference(),
          settings: {
            jsonData: { url: 'https://a.example.com', apiKey: 'fake-secret-value' },
            secureJsonFields: { apiKey: true },
            // The settings API never sends this; the export must not depend on that
            ...{ secureJsonData: { apiKey: 'fake-secret-value' } },
          },
        },
      ],
      new Date()
    );
    expect(JSON.stringify(bundle)).not.toContain('fake-secret-value');
    expect(bundle.plugins[REFERENCE].jsonData).toEqual({ url: 'https://a.example.com' });
  });

  it('leaves out plugins that are not configured at the source', () => {
    const bundle = buildSettingsBundle([{ item: fixtures.reference(), settings: { jsonData: {} } }], new Date());
    expect(bundle.plugins).toEqual({});
  });

  it('names the file after the host and the date', () => {
    expect(bundleFileName('stack.grafana.net', new Date('2026-11-28T23:00:00Z'))).toBe(
      'grafana-settings-stack.grafana.net-2026-11-28.json'
    );
    expect(bundleFileName('a/b c', new Date('2026-01-02T00:00:00Z'))).toBe('grafana-settings-a-b-c-2026-01-02.json');
  });

  it('round trips through the import parser', () => {
    const bundle = buildSettingsBundle(
      [{ item: fixtures.reference(), settings: { jsonData: { url: 'https://a.example.com', headers: { a: 'b' } } } }],
      new Date()
    );
    expect(parseSettingsBundleText(JSON.stringify(bundle))).toEqual(bundle);
  });
});

describe('exportSettingsBundle', () => {
  it('downloads the bundle as a named file, without a server round trip', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://a.example.com' }, { apiKey: true }) });
    const createObjectURL = jest.fn((_blob: Blob) => 'blob:test');
    const revokeObjectURL = jest.fn();
    Object.assign(URL, { createObjectURL, revokeObjectURL });
    const names: string[] = [];
    const click = jest.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
      this: HTMLAnchorElement
    ) {
      names.push(this.download);
    });

    const { bundle, unreadable } = await exportSettingsBundle();

    expect(unreadable).toEqual([SECOND]);
    expect(Object.keys(bundle.plugins)).toEqual([REFERENCE]);
    expect(names).toEqual([expect.stringMatching(/^grafana-settings-.+-\d{4}-\d{2}-\d{2}\.json$/)]);
    const [[blob]] = createObjectURL.mock.calls;
    expect(JSON.parse(await blob.text())).toEqual(bundle);
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:test');
    click.mockRestore();
  });
});

describe('parseSettingsBundle', () => {
  it('rejects a wrong kind', () => {
    expect(() => parseSettingsBundle({ kind: 'something.else', plugins: {} })).toThrow(BundleFormatError);
    expect(() => parseSettingsBundle({ kind: 'something.else', plugins: {} })).toThrow(/not a settings bundle/);
  });

  it('rejects an unsupported version of the format by name', () => {
    expect(() => parseSettingsBundle({ kind: 'grafana.settings-bundle/v9', plugins: {} })).toThrow(
      /grafana.settings-bundle\/v9/
    );
  });

  it('rejects malformed plugins and files that are not JSON', () => {
    expect(() => parseSettingsBundle({ kind: SETTINGS_BUNDLE_KIND, plugins: { a: {} } })).toThrow(/"a"/);
    expect(() => parseSettingsBundle({ kind: SETTINGS_BUNDLE_KIND })).toThrow(/plugins/);
    expect(() => parseSettingsBundle([])).toThrow(BundleFormatError);
    expect(() => parseSettingsBundleText('{nope')).toThrow(/not valid JSON/);
  });
});

describe('importSettingsBundle', () => {
  it('computes added, changed and removed values and writes nothing on a dry run', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://old.example.com', timeout: '10s', undeclared: 1 }) });
    const report = await importSettingsBundle(
      bundleOf({ [REFERENCE]: { jsonData: { url: 'https://new.example.com', maxRetries: 3 } } }),
      { dryRun: true }
    );
    const [plugin] = report.plugins;
    expect(plugin.status).toBe('ready');
    expect(plugin.changes).toEqual([
      {
        key: 'url',
        label: expect.any(String),
        kind: 'changed',
        before: 'https://old.example.com',
        after: 'https://new.example.com',
      },
      { key: 'timeout', label: expect.any(String), kind: 'removed', before: '10s', after: undefined },
      { key: 'maxRetries', label: expect.any(String), kind: 'added', before: undefined, after: 3 },
    ]);
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it('lists plugins that are not installed here and skips them', async () => {
    mockStored({});
    const report = await importSettingsBundle(bundleOf({ 'other-app': { jsonData: { a: 1 } } }), { dryRun: false });
    expect(report.plugins).toEqual([expect.objectContaining({ pluginId: 'other-app', status: 'not-installed' })]);
    expect(getSettings).not.toHaveBeenCalled();
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it('reports a plugin that already matches as unchanged', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://a.example.com', notes: '' }) });
    const report = await importSettingsBundle(
      bundleOf({ [REFERENCE]: { jsonData: { url: 'https://a.example.com' } } }),
      {
        dryRun: false,
      }
    );
    expect(report.plugins[0].status).toBe('unchanged');
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it('preserves undeclared keys and never sends secrets on apply', async () => {
    mockStored({
      [REFERENCE]: stored(
        { url: 'https://old.example.com', undeclared: { keep: true }, enableTelemetry: true },
        { apiKey: true }
      ),
    });
    const report = await importSettingsBundle(
      bundleOf({
        [REFERENCE]: {
          jsonData: { url: 'https://new.example.com', enableTelemetry: false, apiKey: 'fake-secret-value', extra: 1 },
          secrets: ['apiKey'],
        },
      }),
      { dryRun: false }
    );
    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(REFERENCE, {
      enabled: true,
      pinned: false,
      jsonData: { url: 'https://new.example.com', undeclared: { keep: true }, enableTelemetry: true },
      secureJsonData: {},
    });
    expect(JSON.stringify(updateSettings.mock.calls)).not.toContain('fake-secret-value');
    expect(report.plugins[0]).toMatchObject({
      status: 'applied',
      secretsToEnter: [],
      ignoredKeys: expect.arrayContaining(['apiKey', 'enableTelemetry', 'extra']),
    });
  });

  it('names the secrets that are configured at the source but not here', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://a.example.com' }) });
    const report = await importSettingsBundle(
      bundleOf({ [REFERENCE]: { jsonData: { url: 'https://a.example.com' }, secrets: ['apiKey'] } }),
      { dryRun: true }
    );
    expect(report.plugins[0].secretsToEnter).toEqual(['apiKey']);
  });

  it('skips a plugin whose merged result does not validate', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://a.example.com' }), [SECOND]: stored({}) });
    const report = await importSettingsBundle(bundleOf({ [REFERENCE]: { jsonData: { url: 'not a url' } } }), {
      dryRun: false,
    });
    expect(report.plugins[0].status).toBe('invalid');
    expect(report.plugins[0].errors).toHaveLength(1);
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it('keeps going when one plugin fails', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://old.example.com' }), [SECOND]: stored({}) });
    updateSettings.mockImplementation(async (pluginId) => {
      if (pluginId === REFERENCE) {
        throw {
          status: 422,
          data: { message: 'invalid', errors: [{ path: 'jsonData.url', message: 'is unreachable' }] },
        };
      }
      return getSettings(pluginId);
    });
    const report = await importSettingsBundle(
      bundleOf({
        [REFERENCE]: { jsonData: { url: 'https://new.example.com' } },
        [SECOND]: { jsonData: { endpoint: 'https://api.example.com' } },
      }),
      { dryRun: false }
    );
    const byId = Object.fromEntries(report.plugins.map((plugin) => [plugin.pluginId, plugin]));
    expect(byId[REFERENCE]).toMatchObject({ status: 'failed', errors: [expect.stringContaining('is unreachable')] });
    expect(updateSettings).toHaveBeenCalledTimes(2);
    expect(byId[SECOND].status).toBe('applied');
  });

  it('reports a plugin whose settings cannot be read and continues', async () => {
    mockStored({ [REFERENCE]: new Error('Unknown Plugin') });
    const report = await importSettingsBundle(
      bundleOf({ [REFERENCE]: { jsonData: { url: 'https://a.example.com' } } }),
      {
        dryRun: false,
      }
    );
    expect(report.plugins[0]).toMatchObject({ status: 'load-failed' });
  });
});

describe('formatSettingValue', () => {
  it('truncates long values and serializes non strings', () => {
    expect(formatSettingValue('x'.repeat(200))).toHaveLength(81);
    expect(formatSettingValue({ a: 1 })).toBe('{"a":1}');
    expect(formatSettingValue(undefined)).toBe('');
  });
});

describe('ImportDrawer', () => {
  async function pick(contents: string) {
    const user = userEvent.setup();
    render(<ImportDrawer onClose={jest.fn()} />);
    await user.upload(
      screen.getByLabelText('Choose file'),
      new File([contents], 'bundle.json', { type: 'application/json' })
    );
    return user;
  }

  it('previews a dry run, applies it and reports per plugin', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://old.example.com' }) });
    const user = await pick(
      JSON.stringify(
        bundleOf({
          [REFERENCE]: { jsonData: { url: 'https://new.example.com' }, secrets: ['apiKey'] },
          'other-app': { jsonData: { a: 1 } },
        })
      )
    );

    expect(await screen.findByText('Dry run: nothing has been saved')).toBeInTheDocument();
    expect(screen.getByText('https://old.example.com')).toBeInTheDocument();
    expect(screen.getByText('https://new.example.com')).toBeInTheDocument();
    expect(screen.getByText('apiKey')).toBeInTheDocument();
    expect(screen.getByText('Not installed here')).toBeInTheDocument();
    expect(updateSettings).not.toHaveBeenCalled();

    await user.click(screen.getByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByText('Applied')).toBeInTheDocument();
    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('link', { name: 'Open settings' })).toHaveAttribute(
      'href',
      expect.stringContaining(`/admin/plugin-settings/${REFERENCE}`)
    );
    expect(screen.queryByRole('button', { name: /^Apply/ })).not.toBeInTheDocument();
  });

  it('rejects a file of the wrong kind and keeps apply disabled', async () => {
    await pick(JSON.stringify({ kind: 'something.else', plugins: {} }));
    expect(await screen.findByText('This file cannot be imported')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Apply/ })).toBeDisabled();
  });

  it('keeps apply disabled when nothing would change', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://a.example.com' }) });
    await pick(JSON.stringify(bundleOf({ [REFERENCE]: { jsonData: { url: 'https://a.example.com' } } })));
    await waitFor(() => expect(screen.getByText(/Already up to date/)).toBeInTheDocument());
    expect(screen.getByRole('button', { name: /^Apply/ })).toBeDisabled();
  });
});
