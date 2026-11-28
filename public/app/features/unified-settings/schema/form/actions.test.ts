import { getBackendSrv } from '@grafana/runtime';

import { parseSettingsSchema, type SettingsAction } from '../model';

import { actionUrl, runSettingsAction } from './actions';

const fetchMock = jest.fn();

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

function action(path: string): SettingsAction {
  return { id: 'test', label: 'Test', kind: 'test', request: { method: 'GET', path } };
}

function schemaWithPath(path: string) {
  return parseSettingsSchema({
    pluginId: 'p',
    name: 'P',
    placement: {},
    schema: {
      spec: {
        properties: {
          url: {
            type: 'string',
            'x-grafana-action': { id: 'test', label: 'Test', kind: 'test', request: { method: 'GET', path } },
          },
        },
      },
    },
  });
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
  it('stays under the plugin resources', () => {
    expect(actionUrl('my-app', action('/health-check'))).toBe('/api/plugins/my-app/resources/health-check');
  });

  it.each(UNSAFE_PATHS)('refuses %s even if it got past the parser', (path) => {
    expect(() => actionUrl('my-app', action(path))).toThrow('outside the plugin resources');
  });

  it('encodes the plugin id', () => {
    expect(actionUrl('a b', action('/x'))).toBe('/api/plugins/a%20b/resources/x');
  });
});

describe('runSettingsAction', () => {
  beforeEach(() => {
    jest.mocked(getBackendSrv).mockReturnValue({ fetch: fetchMock } as never);
    fetchMock.mockReset();
  });

  it('never sends a request for an unsafe path and reports an error', async () => {
    const result = await runSettingsAction('my-app', action('/%2e%2e/%2e%2e/users'), false);
    expect(fetchMock).not.toHaveBeenCalled();
    expect(result).toMatchObject({ status: 'error', message: expect.stringContaining('outside the plugin resources') });
  });
});
