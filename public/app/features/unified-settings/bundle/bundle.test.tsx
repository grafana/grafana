import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { render } from 'test/test-utils';

import {
  getAppPluginMeta,
  getPluginSettingsObject,
  loadAllSettingsSchemas,
  type PluginSettingsObject,
  updatePluginSettingsObject,
} from '@grafana/runtime/internal';
import { contextSrv } from 'app/core/services/context_srv';

import {
  ANNOTATION_MANAGED_BY,
  ANNOTATION_MANAGED_KEYS,
  ANNOTATION_MANAGED_SECRETS,
  ANNOTATION_MANAGER_ID,
} from '../schema/provenance';
import { fixtures, schemaItem } from '../schema/testUtils';

import { CopyDrawer } from './CopyDrawer';
import { ImportDrawer } from './ImportDrawer';
import { SendSettingsPage, parseTargetOrigin } from './SendSettingsPage';
import { bundleFileName, buildSettingsBundle, exportSettingsBundle } from './export';
import {
  BundleFormatError,
  formatSettingValue,
  importSettingsBundle,
  parseSettingsBundle,
  parseSettingsBundleText,
} from './import';
import {
  OMITTED_KEYS_ANNOTATION,
  REQUIRED_SECRETS_ANNOTATION,
  type SettingsBundle,
  type SettingsBundleItem,
} from './types';

jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  getAppPluginMeta: jest.fn(),
  getPluginSettingsObject: jest.fn(),
  loadAllSettingsSchemas: jest.fn(),
  updatePluginSettingsObject: jest.fn(),
}));

const getSettings = jest.mocked(getPluginSettingsObject);
const updateSettings = jest.mocked(updatePluginSettingsObject);
const getMeta = jest.mocked(getAppPluginMeta);
const loadSchemas = jest.mocked(loadAllSettingsSchemas);

const REFERENCE = 'grafana-pocsettings-app';
const SECOND = 'second-app';

const secondItem = schemaItem(SECOND, {
  type: 'object',
  properties: { endpoint: { type: 'string', title: 'Endpoint', 'x-grafana-tags': ['Network', 'second'] } },
});

const SECRET_APP = 'secret-app';
const secretItem = schemaItem(
  SECRET_APP,
  {
    type: 'object',
    properties: {
      endpoint: { type: 'string', title: 'Endpoint' },
      token: { type: 'string', title: 'Token', writeOnly: true },
    },
  },
  [{ key: 'token', required: true }]
);

function stored(
  jsonData: Record<string, unknown>,
  secureKeys: string[] = [],
  annotations: Record<string, string> = {}
): PluginSettingsObject {
  return {
    pluginId: '',
    source: 'app-platform',
    namespace: 'default',
    resourceVersion: '7',
    annotations,
    enabled: true,
    pinned: false,
    jsonData,
    secureKeys,
  };
}

/** Annotations of an object a provisioning file manages */
function provisioned(keys: string[], secrets: string[] = []) {
  return {
    [ANNOTATION_MANAGED_BY]: 'file-provisioning',
    [ANNOTATION_MANAGER_ID]: 'apps.yaml',
    [ANNOTATION_MANAGED_KEYS]: JSON.stringify(keys),
    [ANNOTATION_MANAGED_SECRETS]: JSON.stringify(secrets),
  };
}

function settingsItem(pluginId: string, jsonData: Record<string, unknown>, secrets?: string[]): SettingsBundleItem {
  return {
    apiVersion: `${pluginId}/v0alpha1`,
    kind: 'Settings',
    metadata: {
      name: 'instance',
      ...(secrets ? { annotations: { [REQUIRED_SECRETS_ANNOTATION]: JSON.stringify(secrets) } } : {}),
    },
    spec: { jsonData },
  };
}

function listOf(...items: SettingsBundleItem[]): SettingsBundle {
  return { apiVersion: 'v1', kind: 'List', metadata: {}, items };
}

function parsed(...items: SettingsBundleItem[]) {
  return parseSettingsBundle(listOf(...items));
}

function mockStored(byPlugin: Record<string, PluginSettingsObject | Error>) {
  getSettings.mockImplementation(async (pluginId: string) => {
    const value = byPlugin[pluginId];
    if (!value || value instanceof Error) {
      throw value ?? new Error('Unknown Plugin');
    }
    return { ...structuredClone(value), pluginId };
  });
}

beforeEach(() => {
  jest.clearAllMocks();
  // An importing admin has plugins:write: the hub requires it
  jest.spyOn(contextSrv, 'hasPermission').mockImplementation((action) => action === 'plugins:write');
  loadSchemas.mockResolvedValue({ items: [fixtures.reference(), secondItem] });
  getMeta.mockImplementation(async (pluginId) => (pluginId === SECOND ? { name: 'Second' } : null) as never);
  updateSettings.mockImplementation(async (pluginId, _update, options) => ({
    settings: await getSettings(pluginId),
    dryRun: Boolean(options?.dryRun),
    dryRunSupported: true,
  }));
});

describe('buildSettingsBundle', () => {
  it('writes a List of Settings objects with declared values and the names of configured secrets', () => {
    const bundle = buildSettingsBundle([
      {
        item: fixtures.reference(),
        settings: stored(
          {
            url: 'https://a.example.com',
            timeout: '30s',
            notes: '',
            undeclared: 'x',
            connectionStatus: 'ok',
            enableTelemetry: true,
          },
          ['apiKey']
        ),
      },
    ]);
    expect(bundle).toEqual({
      apiVersion: 'v1',
      kind: 'List',
      metadata: {},
      items: [
        {
          apiVersion: `${REFERENCE}/v0alpha1`,
          kind: 'Settings',
          metadata: { name: 'instance', annotations: { [REQUIRED_SECRETS_ANNOTATION]: '["apiKey"]' } },
          // Nothing manages this object, so even a field the schema marks `cloud` is the admin's own value
          spec: { jsonData: { url: 'https://a.example.com', timeout: '30s', enableTelemetry: true } },
        },
      ],
    });
  });

  it('leaves out what the manager of the source object set: the manager of the target stack sets those', () => {
    const bundle = buildSettingsBundle([
      {
        item: fixtures.reference(),
        settings: stored(
          { url: 'https://a.example.com', region: 'eu-west', enableTelemetry: true, timeout: '30s' },
          ['apiKey'],
          provisioned(['url', 'region'], ['apiKey'])
        ),
      },
    ]);
    expect(bundle.items[0].spec.jsonData).toEqual({ enableTelemetry: true, timeout: '30s' });
    // Named, so that importing the file leaves the target's own values of them alone
    expect(bundle.items[0].metadata.annotations).toEqual({
      [OMITTED_KEYS_ANNOTATION]: JSON.stringify(['url', 'region']),
    });
  });

  it('never exports a secret, even when the settings object carries it in jsonData', () => {
    const bundle = buildSettingsBundle([
      {
        item: fixtures.reference(),
        settings: stored({ url: 'https://a.example.com', apiKey: 'fake-secret-value' }, ['apiKey']),
      },
    ]);
    expect(JSON.stringify(bundle)).not.toContain('fake-secret-value');
    expect(bundle.items[0].spec.jsonData).toEqual({ url: 'https://a.example.com' });
  });

  it('leaves out plugins that are not configured at the source, and annotations without secrets', () => {
    expect(buildSettingsBundle([{ item: fixtures.reference(), settings: stored({}) }]).items).toEqual([]);
    const [item] = buildSettingsBundle([{ item: secondItem, settings: stored({ endpoint: 'https://x' }) }]).items;
    expect(item.metadata).toEqual({ name: 'instance' });
  });

  it('names the file after the host and the date', () => {
    expect(bundleFileName('stack.grafana.net', new Date('2026-11-28T23:00:00Z'))).toBe(
      'grafana-settings-stack.grafana.net-2026-11-28.json'
    );
    expect(bundleFileName('a/b c', new Date('2026-01-02T00:00:00Z'))).toBe('grafana-settings-a-b-c-2026-01-02.json');
  });

  it('round trips through the import parser', () => {
    const bundle = buildSettingsBundle([
      {
        item: fixtures.reference(),
        settings: stored({ url: 'https://a.example.com', headers: { a: 'b' } }, ['apiKey']),
      },
    ]);
    expect(parseSettingsBundleText(JSON.stringify(bundle))).toEqual({
      plugins: [
        {
          pluginId: REFERENCE,
          jsonData: { url: 'https://a.example.com', headers: { a: 'b' } },
          secrets: ['apiKey'],
          omittedKeys: [],
        },
      ],
    });
  });

  it('previews no change when the file goes back to the stack it came from', async () => {
    const here = stored(
      { url: 'https://a.example.com', region: 'eu-west', timeout: '30s' },
      [],
      provisioned(['region'])
    );
    const bundle = buildSettingsBundle([{ item: fixtures.reference(), settings: here }]);
    mockStored({ [REFERENCE]: here });

    const report = await importSettingsBundle(parseSettingsBundleText(JSON.stringify(bundle)), { dryRun: true });

    expect(report.plugins[0]).toMatchObject({ status: 'unchanged', changes: [], managedHere: [] });
    expect(updateSettings).not.toHaveBeenCalled();
  });
});

describe('exportSettingsBundle', () => {
  it('downloads the bundle as a named file, without a server round trip', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://a.example.com' }, ['apiKey']) });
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
    // Revoked only after the browser took the URL; a synchronous revoke saves the file under a random name
    expect(revokeObjectURL).not.toHaveBeenCalled();

    expect(unreadable).toEqual([SECOND]);
    expect(bundle.items.map((item) => item.apiVersion)).toEqual([`${REFERENCE}/v0alpha1`]);
    expect(names).toEqual([expect.stringMatching(/^grafana-settings-.+-\d{4}-\d{2}-\d{2}\.json$/)]);
    const [[blob]] = createObjectURL.mock.calls;
    expect(JSON.parse(await blob.text())).toEqual(bundle);
    await waitFor(() => expect(revokeObjectURL).toHaveBeenCalledWith('blob:test'));
    click.mockRestore();
  });

  it('fails instead of exporting an empty file when the schemas cannot be listed', async () => {
    loadSchemas.mockResolvedValue({ items: [], error: new Error('schemas are down') });
    const click = jest.spyOn(HTMLAnchorElement.prototype, 'click');
    await expect(exportSettingsBundle()).rejects.toThrow('schemas are down');
    expect(click).not.toHaveBeenCalled();
    click.mockRestore();
  });
});

describe('parseSettingsBundle', () => {
  it('rejects anything that is not a List', () => {
    expect(() => parseSettingsBundle({ kind: 'grafana.settings-bundle/v0alpha1', plugins: {} })).toThrow(
      BundleFormatError
    );
    expect(() => parseSettingsBundle({ kind: 'List' })).toThrow(/not a settings export/);
    expect(() => parseSettingsBundle([])).toThrow(BundleFormatError);
    expect(() => parseSettingsBundleText('{nope')).toThrow(/not valid JSON/);
  });

  it('rejects items that are not plugin Settings objects', () => {
    const valid = settingsItem(REFERENCE, {});
    expect(() => parsed({ ...valid, kind: 'Dashboard' as never })).toThrow(/Item 1 is not a plugin Settings/);
    expect(() => parsed({ ...valid, apiVersion: 'dashboard.grafana.app/v1' })).toThrow(/apiVersion/);
    expect(() => parsed({ ...valid, apiVersion: '../x/v0alpha1' })).toThrow(/apiVersion/);
    expect(() => parsed({ ...valid, metadata: { name: 'other' as never } })).toThrow(/named "instance"/);
    expect(() => parsed({ ...valid, spec: {} as never })).toThrow(/spec.jsonData/);
  });

  it('rejects a malformed required-secrets annotation and duplicate plugins', () => {
    const valid = settingsItem(REFERENCE, {});
    for (const value of ['nope', '{"a":1}', '[1]']) {
      expect(() =>
        parsed({ ...valid, metadata: { name: 'instance', annotations: { [REQUIRED_SECRETS_ANNOTATION]: value } } })
      ).toThrow(REQUIRED_SECRETS_ANNOTATION);
    }
    expect(() => parsed(valid, valid)).toThrow(/more than once/);
  });
});

describe('importSettingsBundle', () => {
  it('computes added, changed and removed values and only dry runs on a preview', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://old.example.com', timeout: '10s', undeclared: 1 }) });
    const report = await importSettingsBundle(
      parsed(settingsItem(REFERENCE, { url: 'https://new.example.com', maxRetries: 3 })),
      { dryRun: true }
    );
    const [plugin] = report.plugins;
    expect(plugin).toMatchObject({ status: 'ready', title: 'Settings reference', serverChecked: true });
    // Tagged like search: the plugin's name (its id here, without plugin meta), then the schema's tags
    expect(plugin.changes).toEqual([
      {
        key: 'url',
        label: expect.any(String),
        kind: 'changed',
        before: 'https://old.example.com',
        after: 'https://new.example.com',
        tags: [REFERENCE],
      },
      {
        key: 'timeout',
        label: expect.any(String),
        kind: 'removed',
        before: '10s',
        after: undefined,
        tags: [REFERENCE],
      },
      { key: 'maxRetries', label: expect.any(String), kind: 'added', before: undefined, after: 3, tags: [REFERENCE] },
    ]);
    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      REFERENCE,
      { jsonData: { url: 'https://new.example.com', undeclared: 1, maxRetries: 3 } },
      { dryRun: true, resourceVersion: '7' }
    );
  });

  it('reports what the server rejects in the dry run as invalid', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://old.example.com' }) });
    updateSettings.mockRejectedValueOnce({
      status: 422,
      data: {
        kind: 'Status',
        message: 'invalid',
        details: { causes: [{ field: 'spec.jsonData.url', message: 'is unreachable' }] },
      },
    });
    const report = await importSettingsBundle(parsed(settingsItem(REFERENCE, { url: 'https://new.example.com' })), {
      dryRun: true,
    });
    expect(report.plugins[0]).toMatchObject({
      status: 'invalid',
      serverChecked: true,
      errors: [expect.stringContaining('is unreachable')],
    });
  });

  it('says when the server cannot dry run', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://old.example.com' }) });
    updateSettings.mockResolvedValueOnce({ dryRun: true, dryRunSupported: false });
    const report = await importSettingsBundle(parsed(settingsItem(REFERENCE, { url: 'https://new.example.com' })), {
      dryRun: true,
    });
    expect(report.plugins[0]).toMatchObject({ status: 'ready', serverChecked: false });
  });

  it('lists plugins that are not installed here and skips them', async () => {
    mockStored({});
    const report = await importSettingsBundle(parsed(settingsItem('other-app', { a: 1 })), { dryRun: false });
    expect(report.plugins).toEqual([expect.objectContaining({ pluginId: 'other-app', status: 'not-installed' })]);
    expect(getSettings).not.toHaveBeenCalled();
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it('compares nothing when the schemas cannot be listed, instead of calling every plugin not installed', async () => {
    loadSchemas.mockResolvedValue({ items: [], error: new Error('schemas are down') });
    const report = await importSettingsBundle(parsed(settingsItem(REFERENCE, { url: 'https://a.example.com' })), {
      dryRun: true,
    });
    expect(report).toEqual({ plugins: [], loadError: expect.stringContaining('schemas are down') });
    expect(getSettings).not.toHaveBeenCalled();
  });

  it('keeps the values of the keys the file omits', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://here.example.com', region: 'eu-west' }) });
    const item = settingsItem(REFERENCE, { url: 'https://here.example.com' });
    item.metadata.annotations = { [OMITTED_KEYS_ANNOTATION]: JSON.stringify(['region']) };
    const report = await importSettingsBundle(parsed(item), { dryRun: true });
    expect(report.plugins[0]).toMatchObject({ status: 'unchanged', changes: [] });
  });

  it('rejects a malformed omitted-keys annotation', () => {
    const item = settingsItem(REFERENCE, {});
    item.metadata.annotations = { [OMITTED_KEYS_ANNOTATION]: '{"region": true}' };
    expect(() => parsed(item)).toThrow(BundleFormatError);
  });

  it('reports a plugin that already matches as unchanged', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://a.example.com', notes: '' }) });
    const report = await importSettingsBundle(parsed(settingsItem(REFERENCE, { url: 'https://a.example.com' })), {
      dryRun: false,
    });
    expect(report.plugins[0].status).toBe('unchanged');
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it('preserves undeclared keys and never sends secrets on apply', async () => {
    mockStored({
      [REFERENCE]: stored({ url: 'https://old.example.com', undeclared: { keep: true }, enableTelemetry: true }, [
        'apiKey',
      ]),
    });
    const report = await importSettingsBundle(
      parsed(
        settingsItem(
          REFERENCE,
          { url: 'https://new.example.com', enableTelemetry: false, apiKey: 'fake-secret-value', extra: 1 },
          ['apiKey']
        )
      ),
      { dryRun: false }
    );
    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      REFERENCE,
      { jsonData: { url: 'https://new.example.com', undeclared: { keep: true }, enableTelemetry: false } },
      { dryRun: false, resourceVersion: '7' }
    );
    expect(JSON.stringify(updateSettings.mock.calls)).not.toContain('fake-secret-value');
    expect(report.plugins[0]).toMatchObject({
      status: 'applied',
      secretsToEnter: [],
      managedHere: [],
      ignoredKeys: expect.arrayContaining(['apiKey', 'extra']),
    });
  });

  it('leaves what this stack manages alone and reports it, instead of failing the plugin', async () => {
    mockStored({
      [REFERENCE]: stored(
        { url: 'https://provisioned.example.com', enableTelemetry: true, region: 'eu-west' },
        [],
        provisioned(['url', 'enableTelemetry', 'region'], ['apiKey'])
      ),
    });
    const report = await importSettingsBundle(
      parsed(
        settingsItem(
          REFERENCE,
          { url: 'https://source.example.com', enableTelemetry: false, region: 'us-east', timeout: '1m' },
          ['apiKey']
        )
      ),
      { dryRun: false }
    );
    // region is cloud-optional: a user write is allowed and takes it over, so it is imported
    expect(updateSettings).toHaveBeenCalledWith(
      REFERENCE,
      {
        jsonData: { url: 'https://provisioned.example.com', enableTelemetry: true, region: 'us-east', timeout: '1m' },
      },
      { dryRun: false, resourceVersion: '7' }
    );
    expect(report.plugins[0]).toMatchObject({
      status: 'applied',
      managedHere: ['url', 'enableTelemetry'],
      // The manager sets that secret here too, so there is nothing to enter
      secretsToEnter: [],
      errors: [],
    });
    expect(report.plugins[0].changes.map((change) => change.key)).toEqual(['region', 'timeout']);
  });

  it('reports a plugin whose only differences are managed here as up to date, with the note', async () => {
    mockStored({
      [REFERENCE]: stored({ url: 'https://provisioned.example.com' }, [], provisioned(['url'])),
    });
    const report = await importSettingsBundle(parsed(settingsItem(REFERENCE, { url: 'https://source.example.com' })), {
      dryRun: true,
    });
    expect(report.plugins[0]).toMatchObject({ status: 'unchanged', managedHere: ['url'] });
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it('names the secrets that are configured at the source but not here', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://a.example.com' }) });
    const bundle = parsed(settingsItem(REFERENCE, { url: 'https://a.example.com' }, ['apiKey']));
    expect((await importSettingsBundle(bundle, { dryRun: true })).plugins[0].secretsToEnter).toEqual(['apiKey']);

    // The API key needs plugins:write; the form locks it for a user without that, so a copy does not ask for it, while
    // a file import still names it
    jest.mocked(contextSrv.hasPermission).mockReturnValue(false);
    const copy = await importSettingsBundle(bundle, { dryRun: true, secrets: {} });
    expect(copy.plugins[0].secretsToEnter).toEqual([]);
    expect((await importSettingsBundle(bundle, { dryRun: true })).plugins[0].secretsToEnter).toEqual(['apiKey']);
  });

  it('skips a plugin whose merged result does not validate, without asking the server', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://a.example.com' }), [SECOND]: stored({}) });
    const report = await importSettingsBundle(parsed(settingsItem(REFERENCE, { url: 'not a url' })), {
      dryRun: true,
    });
    expect(report.plugins[0].status).toBe('invalid');
    expect(report.plugins[0].errors).toHaveLength(1);
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it('keeps going when one plugin fails, and titles plugins without a schema title by their name', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://old.example.com' }), [SECOND]: stored({}) });
    updateSettings.mockImplementation(async (pluginId) => {
      if (pluginId === REFERENCE) {
        throw {
          status: 422,
          data: { message: 'invalid', errors: [{ path: 'jsonData.url', message: 'is unreachable' }] },
        };
      }
      return { settings: await getSettings(pluginId), dryRun: false, dryRunSupported: true };
    });
    const report = await importSettingsBundle(
      parsed(
        settingsItem(REFERENCE, { url: 'https://new.example.com' }),
        settingsItem(SECOND, { endpoint: 'https://api.example.com' })
      ),
      { dryRun: false }
    );
    const byId = Object.fromEntries(report.plugins.map((plugin) => [plugin.pluginId, plugin]));
    expect(byId[REFERENCE]).toMatchObject({ status: 'failed', errors: [expect.stringContaining('is unreachable')] });
    expect(updateSettings).toHaveBeenCalledTimes(2);
    // Tagged like search: the plugin's name first, then the schema's tags, each listed once whatever its case
    expect(byId[SECOND]).toMatchObject({
      status: 'applied',
      title: 'Second',
      changes: [expect.objectContaining({ tags: ['Second', 'Network'] })],
    });
  });

  it('reports a plugin whose settings cannot be read and continues', async () => {
    mockStored({ [REFERENCE]: new Error('Unknown Plugin') });
    const report = await importSettingsBundle(parsed(settingsItem(REFERENCE, { url: 'https://a.example.com' })), {
      dryRun: false,
    });
    expect(report.plugins[0]).toMatchObject({ status: 'load-failed' });
  });

  it('flags a change that takes an editable value over from this stack manager', async () => {
    mockStored({
      [REFERENCE]: stored({ url: 'https://a.example.com', region: 'eu-west' }, [], provisioned(['region'])),
    });
    const report = await importSettingsBundle(
      parsed(settingsItem(REFERENCE, { url: 'https://a.example.com', region: 'us-east' })),
      { dryRun: true }
    );
    expect(report.plugins[0].changes).toEqual([
      expect.objectContaining({ key: 'region', takesOverFrom: 'provisioning (apps.yaml)' }),
    ]);
  });

  it('asks a copy for a required secret that is not set here, then writes it with the note', async () => {
    loadSchemas.mockResolvedValue({ items: [secretItem] });
    mockStored({ [SECRET_APP]: stored({ endpoint: 'https://old.example.com' }) });
    const bundle = parsed(settingsItem(SECRET_APP, { endpoint: 'https://new.example.com' }));
    updateSettings.mockRejectedValue({
      status: 422,
      data: { kind: 'Status', details: { causes: [{ field: 'secure.token', message: 'is required' }] } },
    });

    expect((await importSettingsBundle(bundle, { dryRun: true })).plugins[0].status).toBe('invalid');
    const preview = await importSettingsBundle(bundle, { dryRun: true, secrets: {} });
    expect(preview.plugins[0]).toMatchObject({
      status: 'ready',
      missingSecrets: ['token'],
      errors: [],
      serverChecked: true,
    });

    updateSettings.mockResolvedValue({ dryRun: false, dryRunSupported: true });
    await importSettingsBundle(bundle, {
      dryRun: false,
      secrets: { [SECRET_APP]: { token: 'typed' } },
      message: 'Imported from old.example.com',
    });
    expect(updateSettings).toHaveBeenLastCalledWith(
      SECRET_APP,
      { jsonData: { endpoint: 'https://new.example.com' }, secure: { token: 'typed' } },
      { dryRun: false, resourceVersion: '7', message: 'Imported from old.example.com' }
    );
  });

  it('writes a plugin whose only change on a copy is a typed secret', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://a.example.com' }) });
    const report = await importSettingsBundle(
      parsed(settingsItem(REFERENCE, { url: 'https://a.example.com' }, ['apiKey'])),
      {
        dryRun: false,
        secrets: { [REFERENCE]: { apiKey: 'typed' } },
      }
    );
    expect(report.plugins[0]).toMatchObject({ status: 'applied', secretsToEnter: [] });
    expect(updateSettings).toHaveBeenCalledWith(
      REFERENCE,
      { jsonData: { url: 'https://a.example.com' }, secure: { apiKey: 'typed' } },
      expect.objectContaining({ dryRun: false })
    );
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

  it('previews with a dry run, applies it and reports per plugin', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://old.example.com' }) });
    const user = await pick(
      JSON.stringify(
        listOf(
          settingsItem(REFERENCE, { url: 'https://new.example.com' }, ['apiKey']),
          settingsItem('other-app', { a: 1 })
        )
      )
    );

    expect(await screen.findByText('Dry run: nothing has been saved')).toBeInTheDocument();
    expect(screen.getByText('https://old.example.com')).toBeInTheDocument();
    expect(screen.getByText('https://new.example.com')).toBeInTheDocument();
    expect(within(screen.getByRole('list', { name: 'Tags' })).getByText(REFERENCE)).toBeInTheDocument();
    expect(screen.getByText('API key')).toBeInTheDocument();
    expect(screen.getByText('Not installed here')).toBeInTheDocument();
    expect(screen.queryByText(/Checked in the browser only/)).not.toBeInTheDocument();
    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings.mock.calls[0][2]).toMatchObject({ dryRun: true });

    await user.click(screen.getByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByText('Applied')).toBeInTheDocument();
    expect(updateSettings).toHaveBeenCalledTimes(2);
    expect(updateSettings.mock.calls[1][2]).toMatchObject({ dryRun: false });
    expect(screen.getByRole('link', { name: 'Open settings' })).toHaveAttribute(
      'href',
      expect.stringContaining(`/admin/plugin-settings/${REFERENCE}`)
    );
    expect(screen.queryByRole('button', { name: /^Apply/ })).not.toBeInTheDocument();
  });

  it('says when a change could only be checked in the browser', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://old.example.com' }) });
    updateSettings.mockResolvedValue({ dryRun: true, dryRunSupported: false });
    await pick(JSON.stringify(listOf(settingsItem(REFERENCE, { url: 'https://new.example.com' }))));
    expect(await screen.findByText(/Checked in the browser only/)).toBeInTheDocument();
  });

  it('rejects a file of the old bundle format and keeps apply disabled', async () => {
    await pick(JSON.stringify({ kind: 'grafana.settings-bundle/v0alpha1', plugins: {} }));
    expect(await screen.findByText('This file cannot be imported')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Apply/ })).toBeDisabled();
  });

  it('keeps apply disabled when nothing would change', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://a.example.com' }) });
    await pick(JSON.stringify(listOf(settingsItem(REFERENCE, { url: 'https://a.example.com' }))));
    await waitFor(() => expect(screen.getByText(/Already up to date/)).toBeInTheDocument());
    expect(screen.getByRole('button', { name: /^Apply/ })).toBeDisabled();
  });

  it('says which keys this stack manages instead of listing the plugin as up to date', async () => {
    mockStored({ [REFERENCE]: stored({ url: 'https://provisioned.example.com' }, [], provisioned(['url'])) });
    await pick(JSON.stringify(listOf(settingsItem(REFERENCE, { url: 'https://source.example.com' }))));
    expect(await screen.findByText('Managed on this stack, left as they are: Service URL')).toBeInTheDocument();
    expect(screen.queryByText(/Already up to date/)).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Apply/ })).toBeDisabled();
  });

  it('says when a change takes a value over from this stack manager', async () => {
    mockStored({
      [REFERENCE]: stored({ url: 'https://a.example.com', region: 'eu-west' }, [], provisioned(['region'])),
    });
    await pick(JSON.stringify(listOf(settingsItem(REFERENCE, { url: 'https://a.example.com', region: 'us-east' }))));
    expect(await screen.findByText('Takes over from provisioning (apps.yaml)')).toBeInTheDocument();
    expect(screen.getByText('1 change would be applied.')).toBeInTheDocument();
  });

  it('shows a load error instead of listing every plugin as not installed', async () => {
    loadSchemas.mockResolvedValue({ items: [], error: new Error('schemas are down') });
    await pick(JSON.stringify(listOf(settingsItem(REFERENCE, { url: 'https://a.example.com' }))));
    expect(await screen.findByText('The file cannot be compared with this stack')).toBeInTheDocument();
    expect(screen.queryByText('Not installed here')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Apply/ })).toBeDisabled();
  });
});

describe('CopyDrawer', () => {
  it('previews what the pop-up posts, then applies the ticked changes with the typed secrets', async () => {
    loadSchemas.mockResolvedValue({ items: [fixtures.reference(), secondItem, secretItem] });
    const here = {
      [REFERENCE]: stored({ url: 'https://a.example.com', timeout: '10s' }),
      [SECRET_APP]: stored({ endpoint: 'https://s.example.com' }),
    };
    mockStored(here);
    const popup = { closed: false, close: jest.fn() };
    const open = jest.spyOn(window, 'open').mockReturnValue(popup as unknown as Window);
    const user = userEvent.setup();
    render(<CopyDrawer onClose={jest.fn()} />);

    await user.type(screen.getByLabelText(/Address of the other stack/), 'https://old.example.com/grafana/');
    await user.click(screen.getByRole('button', { name: 'Connect' }));
    expect(open).toHaveBeenCalledWith(
      `https://old.example.com/grafana/admin/plugin-settings/send?to=${encodeURIComponent(window.location.origin)}`,
      '_blank',
      expect.any(String)
    );

    const post = (origin: string, source: unknown = popup) => {
      const bundle = listOf(
        settingsItem(REFERENCE, { url: 'https://b.example.com', timeout: '30s' }, ['apiKey']),
        settingsItem(SECOND, { endpoint: 'https://second.example.com' }),
        settingsItem(SECRET_APP, { endpoint: 'https://t.example.com' })
      );
      const event = new MessageEvent('message', { origin, data: { type: 'grafana-settings-bundle', bundle } });
      Object.defineProperty(event, 'source', { value: source });
      act(() => {
        window.dispatchEvent(event);
      });
    };
    // Another window's message is ignored
    post('https://evil.example.com', {});
    expect(screen.getByText('Waiting for old.example.com')).toBeInTheDocument();
    post('https://old.example.com');
    expect(await screen.findByText('Dry run: nothing has been saved')).toBeInTheDocument();

    expect(screen.getByText('Skipped: unreadable')).toBeInTheDocument();

    await user.click(screen.getByRole('checkbox', { name: 'Import Request timeout (Settings reference)' }));
    await user.type(screen.getByLabelText(/API key/), 'typed-key');
    // A plugin that needs a secret first; leaving it out lifts that, and nothing of it is written
    expect(screen.getByText('Enter the required secrets, or untick their plugins.')).toBeInTheDocument();
    await user.click(screen.getByRole('checkbox', { name: SECRET_APP }));
    expect(screen.getByText('Not imported')).toBeInTheDocument();
    // Readable by now, but it was not previewed: the copy leaves it out
    mockStored({ ...here, [SECOND]: stored({}) });
    await user.click(screen.getByRole('button', { name: 'Apply 2 changes' }));

    expect(await screen.findByText('Applied')).toBeInTheDocument();
    expect(updateSettings).toHaveBeenLastCalledWith(
      REFERENCE,
      { jsonData: { url: 'https://b.example.com', timeout: '10s' }, secure: { apiKey: 'typed-key' } },
      { dryRun: false, resourceVersion: '7', message: 'Imported from old.example.com' }
    );
    expect(updateSettings).not.toHaveBeenCalledWith(SECOND, expect.anything(), expect.anything());
    expect(updateSettings).not.toHaveBeenCalledWith(
      SECRET_APP,
      expect.anything(),
      expect.objectContaining({ dryRun: false })
    );
    open.mockRestore();
  });

  it('refuses plain http beyond this machine, and does not read what a redirected pop-up sends', async () => {
    const popup = { closed: false, close: jest.fn() };
    const open = jest.spyOn(window, 'open').mockReturnValue(popup as unknown as Window);
    const user = userEvent.setup();
    render(<CopyDrawer onClose={jest.fn()} />);
    const address = screen.getByLabelText(/Address of the other stack/);

    await user.type(address, 'http://old.example.com');
    await user.click(screen.getByRole('button', { name: 'Connect' }));
    expect(screen.getByText(/starting with https:\/\//)).toBeInTheDocument();
    expect(open).not.toHaveBeenCalled();

    await user.clear(address);
    await user.type(address, 'https://old.example.com');
    await user.click(screen.getByRole('button', { name: 'Connect' }));
    const event = new MessageEvent('message', {
      origin: 'https://other.example.com',
      data: {
        type: 'grafana-settings-bundle',
        bundle: listOf(settingsItem(REFERENCE, { url: 'https://b.example.com' })),
      },
    });
    Object.defineProperty(event, 'source', { value: popup });
    act(() => {
      window.dispatchEvent(event);
    });
    expect(
      await screen.findByText(/pop-up was on https:\/\/other\.example\.com instead of https:\/\/old\.example\.com/)
    ).toBeInTheDocument();
    expect(popup.close).toHaveBeenCalled();
    expect(updateSettings).not.toHaveBeenCalled();
    open.mockRestore();
  });
});

describe('SendSettingsPage', () => {
  const setOpener = (value: unknown) =>
    Object.defineProperty(window, 'opener', { value, configurable: true, writable: true });
  const renderAt = (to: string) =>
    render(<SendSettingsPage />, {
      historyOptions: { initialEntries: [`/admin/plugin-settings/send?to=${encodeURIComponent(to)}`] },
    });

  beforeEach(() => {
    contextSrv.user.orgId = 1;
  });

  afterEach(() => {
    setOpener(null);
  });

  it('sends the bundle only to the opener at the given origin, then closes', async () => {
    const opener = { closed: false, postMessage: jest.fn() };
    setOpener(opener);
    const close = jest.spyOn(window, 'close').mockImplementation(() => {});
    mockStored({ [REFERENCE]: stored({ url: 'https://a.example.com' }) });
    const user = userEvent.setup();
    renderAt('https://new.example.com');

    const send = await screen.findByRole('button', { name: 'Send settings to https://new.example.com' });
    expect(screen.getByText(`Could not read the settings of: ${SECOND}`)).toBeInTheDocument();
    // Send waits until the window has been in front for a moment with no input, and nothing leaves before the click
    expect(send).toBeDisabled();
    act(() => {
      window.dispatchEvent(new Event('focus'));
    });
    await new Promise((resolve) => setTimeout(resolve, 600));
    act(() => {
      window.dispatchEvent(new Event('pointerdown'));
    });
    await new Promise((resolve) => setTimeout(resolve, 600));
    expect(send).toBeDisabled();
    await waitFor(() => expect(send).toBeEnabled(), { timeout: 2000 });
    expect(opener.postMessage).not.toHaveBeenCalled();
    // The second click of a double-click, or any click of a rapid run, does not send
    fireEvent.click(send, { detail: 2 });
    expect(opener.postMessage).not.toHaveBeenCalled();
    await user.click(send);
    expect(opener.postMessage).toHaveBeenCalledWith(
      { type: 'grafana-settings-bundle', bundle: expect.objectContaining({ kind: 'List' }) },
      'https://new.example.com'
    );
    expect(close).toHaveBeenCalled();
    close.mockRestore();
  });

  it('sends nothing without an opener, or to an origin that is not https', () => {
    const { unmount } = renderAt('https://new.example.com');
    expect(screen.getByText(/only sends to the window that opened it/)).toBeInTheDocument();
    unmount();

    setOpener({ closed: false, postMessage: jest.fn() });
    renderAt('http://new.example.com');
    expect(screen.getByText('The stack to send to must be an https address.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Send settings/ })).not.toBeInTheDocument();
    // Shown as new.example.com, but its origin is evil.example.com
    expect(parseTargetOrigin('https://new.example.com@evil.example.com')).toBeUndefined();
  });
});
