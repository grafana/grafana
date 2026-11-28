import { of } from 'rxjs';

import { getBackendSrv } from '@grafana/runtime';

import { parseSettingsSchema, type SettingsAction } from '../model';
import { schemaItem } from '../testUtils';

import { actionUrl, runSettingsAction } from './actions';

const fetchMock = jest.fn();

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  getPluginResourcesBaseUrl: jest.fn(async (pluginId: string) => `/api/plugins/${pluginId}/resources`),
}));

const LEGACY_BASE = '/api/plugins/my-app/resources';
const APP_PLATFORM_BASE = '/apis/my-app/v0alpha1/namespaces/default/app/instance/resources';

function action(path: string): SettingsAction {
  return { id: 'test', label: 'Test', kind: 'test', request: { method: 'GET', path } };
}

function schemaWithPath(path: string) {
  return parseSettingsSchema(
    schemaItem('p', {
      properties: {
        url: {
          type: 'string',
          'x-grafana-action': { id: 'test', label: 'Test', kind: 'test', request: { method: 'GET', path } },
        },
      },
    })
  );
}

const UNSAFE_PATHS = [
  '/%2e%2e/%2e%2e/users',
  '/.%2e/admin',
  '/%2e./admin',
  '/%2E%2E/admin',
  '/a/%2e%2e/b',
  '/%2fadmin',
  '/../../users',
  '/a/../b',
  '/./a',
  '/..',
  '//evil.example.com/x',
  '/health?admin=true',
  '/health;jsessionid=1',
  '/health#frag',
  '/health check',
  '/a\\b',
  'health',
  'https://evil.example.com/x',
];

describe('x-grafana-action request path', () => {
  it.each(['/health-check', '/health/check', '/v1/items/42', "/a-b_c.d~e!$&'()*+,=:@", '/'])('accepts %s', (path) => {
    const model = schemaWithPath(path);
    expect(model.fieldsByKey.url.action?.request.path).toBe(path);
    expect(model.issues).toEqual([]);
  });

  it.each(UNSAFE_PATHS)('drops the action for %s and reports it', (path) => {
    const model = schemaWithPath(path);
    expect(model.fieldsByKey.url.action).toBeUndefined();
    expect(model.issues.map((i) => i.path)).toContain('url');
  });

  it('keeps dot segments that are part of a name', () => {
    expect(schemaWithPath('/a..b/c.').fieldsByKey.url.action).toBeDefined();
  });
});

describe('actionUrl', () => {
  it.each([LEGACY_BASE, APP_PLATFORM_BASE])('stays under the plugin resources at %s', (base) => {
    expect(actionUrl(base, action('/health-check'))).toBe(`${base}/health-check`);
  });

  it.each(UNSAFE_PATHS)('refuses %s even if it got past the parser', (path) => {
    expect(() => actionUrl(LEGACY_BASE, action(path))).toThrow('outside the plugin resources');
    expect(() => actionUrl(APP_PLATFORM_BASE, action(path))).toThrow('outside the plugin resources');
  });
});

describe('runSettingsAction', () => {
  beforeEach(() => {
    jest.mocked(getBackendSrv).mockReturnValue({ fetch: fetchMock } as never);
    fetchMock.mockReset();
  });

  it('calls the resource under the base URL the runtime resolves', async () => {
    fetchMock.mockReturnValue(of({ data: { message: 'ok' } }));
    const result = await runSettingsAction('my-app', action('/health-check'), false);
    expect(fetchMock).toHaveBeenCalledWith(expect.objectContaining({ url: `${LEGACY_BASE}/health-check` }));
    expect(result).toEqual({ status: 'success', message: 'ok', unsaved: false });
  });

  it('never sends a request for an unsafe path and reports an error', async () => {
    const result = await runSettingsAction('my-app', action('/%2e%2e/%2e%2e/users'), false);
    expect(fetchMock).not.toHaveBeenCalled();
    expect(result).toMatchObject({ status: 'error', message: expect.stringContaining('outside the plugin resources') });
  });
});
