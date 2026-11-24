import type { Compiler } from '@rspack/core';

export const WORKER_LAYER = 'worker';
const UNSHARED_PREFIX = 'worker-unshared/';
const PLUGIN_NAME = 'GrafanaFederationWorkers';

// A web worker is a separate runtime. It has no host container and no shared scope, so it has to
// bundle its own copy of everything it imports, as it does without federation. Two things get in
// the way, and this plugin handles both for the modules in the worker layer:
//
// 1. A consumed shared module is registered asynchronously through the sharing runtime, but a
//    worker requires it synchronously at startup, which fails with "Cannot read properties of
//    undefined (reading 'call')". The layer keeps worker modules apart from the app's copies, and
//    requests for shared packages from that layer go through an alias that the share plugin does
//    not intercept. `workerAliases` has to be added to `resolve.alias`.
// 2. The federation runtime is embedded in every entry chunk, workers included, and it assigns
//    `__webpack_require__.f.consumes`. A worker never loads a chunk, so its runtime has no
//    `__webpack_require__.f` and the startup throws. Requiring `ensureChunk` makes the runtime
//    define it.
export function workerAliases(sharedRequests: readonly string[]): Record<string, string> {
  return Object.fromEntries(sharedRequests.map((request) => [`${UNSHARED_PREFIX}${request}$`, request]));
}

export class FederationWorkersPlugin {
  private readonly shared: ReadonlySet<string>;

  constructor(sharedRequests: readonly string[]) {
    this.shared = new Set(sharedRequests);
  }

  apply(compiler: Compiler) {
    const { RuntimeGlobals } = compiler.rspack;

    compiler.hooks.normalModuleFactory.tap(PLUGIN_NAME, (factory) => {
      factory.hooks.beforeResolve.tap(PLUGIN_NAME, (data) => {
        if (data.contextInfo?.issuerLayer === WORKER_LAYER && this.shared.has(data.request)) {
          data.request = UNSHARED_PREFIX + data.request;
        }
      });
    });

    compiler.hooks.thisCompilation.tap(PLUGIN_NAME, (compilation) => {
      compilation.hooks.runtimeRequirementInTree
        .for(RuntimeGlobals.initializeSharing)
        .tap(PLUGIN_NAME, (_chunk, set) => {
          set.add(RuntimeGlobals.ensureChunk);
        });
    });
  }
}
