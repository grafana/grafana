import { config } from '../../config';
import { type BackendSrv, setBackendSrv } from '../backendSrv';
import { setLogger } from '../logging/registry';

import { loadAllSettingsSchemas, loadSettingsSchema, resetSettingsSchemasCacheForTests } from './settingsSchemas';

const logger = {
  logDebug: jest.fn(),
  logError: jest.fn(),
  logInfo: jest.fn(),
  logMeasurement: jest.fn(),
  logWarning: jest.fn(),
};

const schema = (pluginId: string) => ({
  kind: 'SettingsSchema',
  apiVersion: 'plugins.grafana.app/v0alpha1',
  metadata: { name: pluginId, namespace: 'default' },
  spec: { pluginId, version: '1.0.0', settings: { spec: {} } },
  status: {},
});

const get = jest.fn();
const url = '/apis/plugins.grafana.app/v0alpha1/namespaces/default/settingsschemas';

beforeEach(() => {
  jest.clearAllMocks();
  resetSettingsSchemasCacheForTests();
  config.namespace = 'default';
  setLogger('grafana/runtime.plugins.meta', logger);
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  setBackendSrv({ get } as unknown as BackendSrv);
});

describe('loadAllSettingsSchemas', () => {
  it('returns the list, requested once', async () => {
    get.mockResolvedValue({ items: [schema('a')] });
    expect(await loadAllSettingsSchemas()).toEqual({ items: [schema('a')] });
    await loadAllSettingsSchemas();
    expect(get).toHaveBeenCalledTimes(1);
    expect(get).toHaveBeenCalledWith(url, undefined, undefined, { showErrorAlert: false });
  });

  it('tells a failure from an empty list, logs it and retries on the next call', async () => {
    get.mockRejectedValueOnce({ status: 500, data: { message: 'boom' } });
    const failed = await loadAllSettingsSchemas();
    expect(failed.items).toEqual([]);
    expect(failed.error?.message).toBe('boom');
    expect(logger.logError).toHaveBeenCalled();

    get.mockResolvedValueOnce({});
    expect(await loadAllSettingsSchemas()).toEqual({ items: [] });
    expect(get).toHaveBeenCalledTimes(2);
  });
});

describe('loadSettingsSchema', () => {
  it('returns one schema, cached', async () => {
    get.mockResolvedValue(schema('a'));
    expect(await loadSettingsSchema('a')).toEqual(schema('a'));
    await loadSettingsSchema('a');
    expect(get).toHaveBeenCalledTimes(1);
    expect(get.mock.calls[0][0]).toBe(`${url}/a`);
  });

  it('answers undefined for a plugin without one, warning only on other failures', async () => {
    get.mockRejectedValueOnce({ status: 404 });
    expect(await loadSettingsSchema('a')).toBeUndefined();
    expect(logger.logWarning).not.toHaveBeenCalled();

    get.mockRejectedValueOnce({ status: 500 });
    expect(await loadSettingsSchema('a')).toBeUndefined();
    expect(logger.logWarning).toHaveBeenCalledTimes(1);
  });
});
