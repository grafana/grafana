const mockLogInfo = jest.fn();

jest.mock('@grafana/runtime/unstable', () => ({
  ...jest.requireActual('@grafana/runtime/unstable'),
  getLogger: () => ({ logInfo: mockLogInfo }),
}));

import { config } from '@grafana/runtime';

jest.mock('./pluginInfoCache', () => ({
  ...jest.requireActual('./pluginInfoCache'),
  resolvePluginUrlWithCache: (url: string) => `${url}?_cache=1234`,
}));

import { http, HttpResponse } from 'msw';

import { isPluginFilesLoadError } from './pluginFilesLoadError';
import { server } from './pluginLoader.mock';
import { SystemJS } from './systemjs';
import {
  decorateSystemJSFetch,
  decorateSystemJSInstantiate,
  decorateSystemJSResolve,
  getLoadPluginCssUrl,
} from './systemjsHooks';
import { type SystemJSRegistration, type SystemJSWithLoaderHooks } from './types';

describe('SystemJS Loader Hooks', () => {
  const systemJSPrototype: SystemJSWithLoaderHooks = SystemJS.constructor.prototype;
  const originalFetch = systemJSPrototype.fetch;
  const originalResolve = systemJSPrototype.resolve;

  beforeAll(() => {
    server.listen();
    systemJSPrototype.resolve = (moduleId: string) => moduleId;
    systemJSPrototype.shouldFetch = () => true;
    // because server.listen() patches fetch, we need to reassign this to the systemJSPrototype
    // this is identical to what happens in the original code: https://github.com/systemjs/systemjs/blob/main/src/features/fetch-load.js#L12
    systemJSPrototype.fetch = window.fetch;
  });
  afterEach(() => server.resetHandlers());
  afterAll(() => {
    SystemJS.constructor.prototype.resolve = originalResolve;
    SystemJS.constructor.prototype.fetch = originalFetch;
    server.close();
  });

  describe('decorateSystemJSFetch', () => {
    it('only transforms plugin source code hosted on cdn with cdn paths', async () => {
      config.pluginsCDNBaseURL = 'http://my-cdn.com/plugins';
      const cdnUrl = 'http://my-cdn.com/plugins/my-plugin/v1.0.0/public/plugins/my-plugin/module.js';
      const cdnResult = await decorateSystemJSFetch(systemJSPrototype.fetch, cdnUrl, {});
      const cdnSource = await cdnResult.text();

      expect(cdnSource).toContain('var pluginPath = "http://my-cdn.com/plugins/my-plugin/v1.0.0/public/plugins/";');

      const url = '/public/plugins/mockAmdModule/module.js';
      const result = await decorateSystemJSFetch(systemJSPrototype.fetch, url, {});
      const source = await result.text();
      expect(source).toContain('var pluginPath = "/public/plugins/";');
    });
  });

  describe('plugin file load errors', () => {
    it('matches the error that SystemJS gives for a module.js with a 404', async () => {
      server.use(
        http.get('/public/plugins/missing-app/module.js', () => new HttpResponse('Not found', { status: 404 }))
      );

      const error = await SystemJS.import('http://localhost/public/plugins/missing-app/module.js').catch((e) => e);

      expect(error.message).toMatch(
        /^404 Not Found, loading http:\/\/localhost\/public\/plugins\/missing-app\/module\.js/
      );
      expect(isPluginFilesLoadError(error)).toBe(true);
    });

    it('marks a network or integrity failure as a plugin file load error', async () => {
      const url = 'http://localhost/public/plugins/my-app/module.js?_cache=1.0.0';
      const integrityError = new TypeError('Failed to fetch');
      const failingFetch = jest.fn().mockRejectedValue(integrityError);

      const result = decorateSystemJSFetch(failingFetch, url, { integrity: 'sha256-abc' });

      await expect(result).rejects.toMatchObject({ name: 'PluginFileFetchError', cause: integrityError });
      await expect(result.catch((error) => isPluginFilesLoadError(error))).resolves.toBe(true);
    });
  });

  describe('decorateSystemJSResolve', () => {
    it('removes legacy wildcard from resolved url', () => {
      const id = '/public/plugins/my-datasource/styles.css!';
      const result = decorateSystemJSResolve.bind(systemJSPrototype)(originalResolve, id);

      expect(result).toBe('http://localhost/public/plugins/my-datasource/styles.css?_cache=1234');
    });
    it('adds default js extension to resolved url', () => {
      // test against missing extension
      const id = '/public/plugins/my-plugin/traffic_light';
      const result = decorateSystemJSResolve.bind(systemJSPrototype)(originalResolve, id);

      expect(result).toBe('http://localhost/public/plugins/my-plugin/traffic_light.js?_cache=1234');

      // test against missing extension with periods in filename
      const id2 = '/public/plugins/my-plugin/lib/flot/jquery.flot.gauge';
      const result2 = decorateSystemJSResolve.bind(systemJSPrototype)(originalResolve, id2);

      expect(result2).toBe('http://localhost/public/plugins/my-plugin/lib/flot/jquery.flot.gauge.js?_cache=1234');

      // test against bare specifiers
      const id3 = 'package:lodash';
      const result3 = decorateSystemJSResolve.bind(systemJSPrototype)(originalResolve, id3);

      expect(result3).toBe('package:lodash');

      // test against file extensions systemjs can load
      const id4 = '/public/plugins/my-plugin/traffic_light.js';
      const result4 = decorateSystemJSResolve.bind(systemJSPrototype)(originalResolve, id4);

      expect(result4).toBe('http://localhost/public/plugins/my-plugin/traffic_light.js?_cache=1234');

      const id5 = '/public/plugins/my-plugin/traffic_light.css';
      const result5 = decorateSystemJSResolve.bind(systemJSPrototype)(originalResolve, id5);

      expect(result5).toBe('http://localhost/public/plugins/my-plugin/traffic_light.css?_cache=1234');

      const id6 = '/public/plugins/my-plugin/traffic_light.json';
      const result6 = decorateSystemJSResolve.bind(systemJSPrototype)(originalResolve, id6);

      expect(result6).toBe('http://localhost/public/plugins/my-plugin/traffic_light.json');

      const id7 = '/public/plugins/my-plugin/traffic_light.wasm';
      const result7 = decorateSystemJSResolve.bind(systemJSPrototype)(originalResolve, id7);

      expect(result7).toBe('http://localhost/public/plugins/my-plugin/traffic_light.wasm');
    });
    it('resolves loadPluginCSS urls correctly', () => {
      const id = 'plugins/my-plugin/dark.css';
      const result = decorateSystemJSResolve.bind(systemJSPrototype)(originalResolve, id);

      expect(result).toBe('http://localhost/public/plugins/my-plugin/dark.css?_cache=1234');
    });
    it('adds cache query param to resolved module.js url', () => {
      const id = '/public/plugins/my-plugin/module.js';
      const result = decorateSystemJSResolve.bind(systemJSPrototype)(originalResolve, id);

      expect(result).toBe('http://localhost/public/plugins/my-plugin/module.js?_cache=1234');
    });
  });
});

describe('getLoadPluginCssUrl', () => {
  test('should return a fallback path if SystemJS.entries is empty', () => {
    const path = 'plugins/sample-plugin/styles/dark.css';
    const result = getLoadPluginCssUrl(path);

    expect(result).toBe(`/public/${path}`);
  });

  test('should return a resolved url if SystemJS a entry exists', () => {
    SystemJS.set('http://localhost/public/plugins/sample-plugin/module.js', {});
    const path = 'plugins/sample-plugin/styles/dark.css';
    const result = getLoadPluginCssUrl(path);

    expect(result).toBe('http://localhost/public/plugins/sample-plugin/styles/dark.css');
  });

  test('should return a resolved url for entries that live on a cdn', () => {
    SystemJS.set('http://my-cdn.com/sample-cdn-plugin/1.0.0/public/plugins/sample-cdn-plugin/module.js', {});
    const path = 'plugins/sample-cdn-plugin/styles/dark.css';
    const result = getLoadPluginCssUrl(path);

    expect(result).toBe('http://my-cdn.com/sample-cdn-plugin/1.0.0/public/plugins/sample-cdn-plugin/styles/dark.css');
  });
});
describe('decorateSystemJSInstantiate', () => {
  const systemJSPrototype: SystemJSWithLoaderHooks = SystemJS.constructor.prototype;
  const context: System.Context = { import: jest.fn(), meta: { url: '' } };

  beforeEach(() => {
    mockLogInfo.mockClear();
    config.pluginImportTelemetryPackages = ['react-router-dom', 'react-router'];
  });

  it('reports shared dependency imports with the plugin ID without changing their values', async () => {
    let importedUseHistory: (() => string) | undefined;
    let Switch: (() => string) | undefined;
    let router: System.Module | undefined;
    const registration: SystemJSRegistration = [
      ['react-router-dom'],
      () => ({
        setters: [
          (module) => {
            importedUseHistory = module.useHistory;
            Switch = module.Switch;
            router = module;
          },
        ],
        execute: () => ({
          history: importedUseHistory?.(),
          switchValue: Switch?.(),
          routesValue: router?.Routes(),
        }),
      }),
    ];
    const instantiate = jest.fn(async () => registration);

    const decoratedRegistration = await decorateSystemJSInstantiate.call(
      systemJSPrototype,
      instantiate,
      'https://example.com/public/plugins/acme-panel/module.js'
    );
    const declaration = decoratedRegistration![1](() => undefined, context);
    const dependency = {
      useHistory: () => 'history',
      Switch: () => 'switch',
      Routes: () => 'routes',
    };

    declaration.setters![0](dependency);
    declaration.setters![0](dependency);

    expect(declaration.execute?.()).toEqual({
      history: 'history',
      switchValue: 'switch',
      routesValue: 'routes',
    });
    expect(mockLogInfo.mock.calls).toEqual([
      [
        'Plugin accessed shared dependency import',
        {
          pluginId: 'acme-panel',
          dependencyName: 'react-router-dom',
          importName: 'useHistory',
        },
      ],
      [
        'Plugin accessed shared dependency import',
        {
          pluginId: 'acme-panel',
          dependencyName: 'react-router-dom',
          importName: 'Switch',
        },
      ],
      [
        'Plugin accessed shared dependency import',
        {
          pluginId: 'acme-panel',
          dependencyName: 'react-router-dom',
          importName: 'Routes',
        },
      ],
    ]);
  });

  it('reports react-router exports but ignores SystemJS interop exports', async () => {
    let importedUseRoutes: (() => string) | undefined;
    let interopExports: unknown[];
    const registration: SystemJSRegistration = [
      ['react-router'],
      () => ({
        setters: [
          (module) => {
            interopExports = [module.__esModule, module.__useDefault];
            importedUseRoutes = module.useRoutes;
          },
        ],
        execute: () => ({ routes: importedUseRoutes?.(), interopExports }),
      }),
    ];
    const instantiate = jest.fn(async () => registration);

    const decoratedRegistration = await decorateSystemJSInstantiate.call(
      systemJSPrototype,
      instantiate,
      'https://example.com/public/plugins/acme-router-panel/module.js'
    );
    const declaration = decoratedRegistration![1](() => undefined, context);

    declaration.setters![0]({
      __esModule: true,
      __useDefault: true,
      useRoutes: () => 'routes',
    });
    expect(declaration.execute?.()).toEqual({ routes: 'routes', interopExports: [true, true] });
    expect(mockLogInfo).toHaveBeenCalledTimes(1);
    expect(mockLogInfo).toHaveBeenCalledWith('Plugin accessed shared dependency import', {
      pluginId: 'acme-router-panel',
      dependencyName: 'react-router',
      importName: 'useRoutes',
    });
  });

  it.each([
    {
      name: 'single export',
      packages: ['@grafana/ui:Button', '@grafana/ui:__esModule'],
      expected: ['Button'],
    },
    {
      name: 'multiple exports',
      packages: ['@grafana/ui:Button', '@grafana/ui:Input', '@grafana/ui:Button'],
      expected: ['Button', 'Input'],
    },
    {
      name: 'whole package after a selector',
      packages: ['@grafana/ui:Button', '@grafana/ui'],
      expected: ['Button', 'Input'],
    },
    {
      name: 'whole package before a selector',
      packages: ['@grafana/ui', '@grafana/ui:Button'],
      expected: ['Button', 'Input'],
    },
  ])('reports $name without changing import values or reporting duplicates', async ({ name, packages, expected }) => {
    config.pluginImportTelemetryPackages = packages;
    let importedValues: unknown[] = [];
    const dependency = { Button: () => 'button', Input: () => 'input', __esModule: true };
    const registration: SystemJSRegistration = [
      ['@grafana/ui'],
      () => ({
        setters: [
          (module) => {
            importedValues = [module.Button, module.Input, module.__esModule];
          },
        ],
        execute: () => importedValues,
      }),
    ];
    const pluginId = `acme-${name.replaceAll(' ', '-')}`;
    const decoratedRegistration = await decorateSystemJSInstantiate.call(
      systemJSPrototype,
      async () => registration,
      `https://example.com/public/plugins/${pluginId}/module.js`
    );
    const declaration = decoratedRegistration![1](() => undefined, context);

    declaration.setters![0](dependency);
    declaration.setters![0](dependency);

    expect(declaration.execute?.()).toEqual([dependency.Button, dependency.Input, true]);
    expect(mockLogInfo.mock.calls).toEqual(
      expected.map((importName) => [
        'Plugin accessed shared dependency import',
        { pluginId, dependencyName: '@grafana/ui', importName },
      ])
    );
  });

  it('does not decorate unconfigured shared dependencies', async () => {
    config.pluginImportTelemetryPackages = [];
    const registration: SystemJSRegistration = [['react-router-dom'], () => ({ setters: [] })];
    const instantiate = jest.fn(async () => registration);

    const result = await decorateSystemJSInstantiate.call(
      systemJSPrototype,
      instantiate,
      'https://example.com/public/plugins/acme-panel/module.js'
    );

    expect(result).toBe(registration);
    expect(mockLogInfo).not.toHaveBeenCalled();
  });

  it('does not decorate modules outside plugin paths', async () => {
    const registration: SystemJSRegistration = [['react-router-dom'], () => ({ setters: [] })];
    const instantiate = jest.fn(async () => registration);

    const result = await decorateSystemJSInstantiate.call(
      systemJSPrototype,
      instantiate,
      'https://example.com/public/app/core/module.js'
    );

    expect(result).toBe(registration);
    expect(mockLogInfo).not.toHaveBeenCalled();
  });
});
