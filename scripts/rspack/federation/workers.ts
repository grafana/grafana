import type { Compiler } from '@rspack/core';

const PLUGIN_NAME = 'GrafanaFederationWorkers';

// The federation runtime is embedded in every entry chunk, workers included, and it assigns
// `__webpack_require__.f.consumes`. A worker never loads a chunk, so its runtime has no
// `__webpack_require__.f` and startup throws. Requiring `ensureChunk` makes the runtime define it.
export class FederationWorkersPlugin {
  apply(compiler: Compiler) {
    const { RuntimeGlobals } = compiler.rspack;

    compiler.hooks.thisCompilation.tap(PLUGIN_NAME, (compilation) => {
      compilation.hooks.runtimeRequirementInTree
        .for(RuntimeGlobals.initializeSharing)
        .tap(PLUGIN_NAME, (_chunk, set) => {
          set.add(RuntimeGlobals.ensureChunk);
        });
    });
  }
}
