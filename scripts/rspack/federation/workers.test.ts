import { afterEach, describe, expect, it, vi } from 'vitest';

import { withFederationHost } from './config.ts';
import { FederationWorkersPlugin, WORKER_LAYER, workerAliases } from './workers.ts';

type BeforeResolve = (data: { request: string; contextInfo?: { issuerLayer?: string | null } }) => void;
type RuntimeRequirement = (chunk: unknown, set: Set<string>) => void;

// Collects the callbacks that the plugin taps, so the tests can call them like rspack does.
function applyPlugin(shared: string[]) {
  const taps: { beforeResolve?: BeforeResolve; initializeSharing?: RuntimeRequirement } = {};
  const ENSURE_CHUNK = '__webpack_require__.e';
  const INITIALIZE_SHARING = '__webpack_require__.I';
  const compiler = {
    rspack: { RuntimeGlobals: { ensureChunk: ENSURE_CHUNK, initializeSharing: INITIALIZE_SHARING } },
    hooks: {
      normalModuleFactory: {
        tap: (_name: string, cb: (factory: unknown) => void) =>
          cb({ hooks: { beforeResolve: { tap: (_n: string, fn: BeforeResolve) => (taps.beforeResolve = fn) } } }),
      },
      thisCompilation: {
        tap: (_name: string, cb: (compilation: unknown) => void) =>
          cb({
            hooks: {
              runtimeRequirementInTree: {
                for: (key: string) => ({
                  tap: (_n: string, fn: RuntimeRequirement) => {
                    expect(key).toBe(INITIALIZE_SHARING);
                    taps.initializeSharing = fn;
                  },
                }),
              },
            },
          }),
      },
    },
  };
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  new FederationWorkersPlugin(shared).apply(compiler as never);
  return { taps, ENSURE_CHUNK };
}

describe('workerAliases', () => {
  it('maps each prefixed request back to the shared package, exact match only', () => {
    expect(workerAliases(['react', 'react/jsx-runtime'])).toEqual({
      'worker-unshared/react$': 'react',
      'worker-unshared/react/jsx-runtime$': 'react/jsx-runtime',
    });
  });
});

describe('FederationWorkersPlugin', () => {
  it('redirects a shared request from the worker layer so the share plugin skips it', () => {
    const { taps } = applyPlugin(['@grafana/data']);
    const data = { request: '@grafana/data', contextInfo: { issuerLayer: WORKER_LAYER } };
    taps.beforeResolve?.(data);
    expect(data.request).toBe('worker-unshared/@grafana/data');
  });

  it('leaves app modules, other layers, and unshared requests alone', () => {
    const { taps } = applyPlugin(['@grafana/data']);
    const app = { request: '@grafana/data', contextInfo: { issuerLayer: null } };
    const other = { request: '@grafana/data', contextInfo: { issuerLayer: 'other' } };
    const unshared = { request: 'lodash', contextInfo: { issuerLayer: WORKER_LAYER } };
    [app, other, unshared].forEach((data) => taps.beforeResolve?.(data));
    expect([app.request, other.request, unshared.request]).toEqual(['@grafana/data', '@grafana/data', 'lodash']);
  });

  it('requires ensureChunk wherever the sharing runtime is required', () => {
    const { taps, ENSURE_CHUNK } = applyPlugin([]);
    const set = new Set<string>();
    taps.initializeSharing?.({}, set);
    expect(set.has(ENSURE_CHUNK)).toBe(true);
  });
});

describe('withFederationHost', () => {
  afterEach(() => {
    vi.unstubAllEnvs();
  });

  it('returns the config untouched without the flag', () => {
    vi.stubEnv('GF_MF_HOST', '');
    const config = { output: { chunkFormat: 'array-push' as const }, plugins: [] };
    expect(withFederationHost(config)).toBe(config);
  });

  it('with the flag, replaces the production chunk format and layers worker entries', () => {
    vi.stubEnv('GF_MF_HOST', '1');
    const built = withFederationHost({
      output: { chunkFormat: 'array-push', chunkLoading: 'jsonp' },
      resolve: { alias: { react: '/x/react' } },
      plugins: [],
    });

    expect(built.output?.chunkFormat).toBe('module');
    expect(built.output?.chunkLoading).toBe('import');
    expect(built.module?.rules).toContainEqual({ dependency: 'worker', layer: WORKER_LAYER });
    // The worker aliases are added to, not instead of, the existing aliases.
    expect(built.resolve?.alias).toMatchObject({ react: '/x/react', 'worker-unshared/react$': 'react' });
    expect(built.plugins?.map((plugin) => plugin?.constructor?.name)).toContain('FederationWorkersPlugin');
  });
});
