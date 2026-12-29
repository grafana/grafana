import type * as core from 'echarts/core';

export type EChartsCore = Pick<typeof core, 'helper' | 'use' | 'registerUpdateLifecycle' | 'graphic'>;
export type EChartsModules = Extract<Parameters<typeof core.use>[0], unknown[]>;

export interface EChartsExtension {
  /** Stable across bundles. Change the revision only when registrations are incompatible. */
  readonly id: string;
  readonly revision: number;
  /** Only available on the first call to initializeECharts for this runtime. */
  beforeUse?(runtime: EChartsCore): void;
  afterUse?(runtime: EChartsCore): void;
}

type Registration = { revision: number; status: 'registering' | 'ready' | 'failed' };
interface Registry {
  revision: number;
  phase: 'new' | 'initializing' | 'ready' | 'failed';
  extensions: Map<string, Registration>;
}

// Independent bundles can wrap the same ECharts namespace. Its use function
// identifies the module registry even when the namespace objects differ.
const key = Symbol.for('@grafana/echarts-initializer');
const protocol = 2;

function registryFor(runtime: EChartsCore): Registry {
  const owner: typeof core.use & { [key]?: Registry } = runtime.use;
  const previous = owner[key];
  if (previous) {
    if (previous.revision !== protocol) {
      throw new Error('Incompatible Grafana ECharts initializer');
    }
    return previous;
  }
  const registry: Registry = { revision: protocol, phase: 'new', extensions: new Map() };
  Object.defineProperty(owner, key, { value: registry });
  return registry;
}

// Validate the entire batch before installing any hooks. A second bundle may
// supply a different function object for the same extension.
function pendingExtensions(registry: Registry, extensions: readonly EChartsExtension[]) {
  const pending = new Map<string, EChartsExtension>();
  for (const extension of extensions) {
    const { id, revision } = extension;
    const previous = registry.extensions.get(id);
    const known = previous ?? pending.get(id);
    if (known && known.revision !== revision) {
      throw new Error(`Incompatible ECharts extension revision: ${id}`);
    }
    if (previous && previous.status !== 'ready') {
      throw new Error(`ECharts extension ${id} is ${previous.status}`);
    }
    if (known) {
      continue;
    }
    if (extension.beforeUse && registry.phase !== 'new') {
      throw new Error(`ECharts extension ${id} requires registration before the first use`);
    }
    pending.set(id, extension);
  }
  return Array.from(pending.values());
}

/** Install native modules and optional Grafana hooks on the caller's runtime. */
export function initializeECharts(
  runtime: EChartsCore,
  modules: EChartsModules,
  extensions: readonly EChartsExtension[] = []
) {
  const registry = registryFor(runtime);

  function install(batch: readonly EChartsExtension[], nativeModules?: EChartsModules) {
    if (registry.phase === 'failed' || registry.phase === 'initializing') {
      throw new Error(`ECharts initialization is ${registry.phase}`);
    }
    const pending = pendingExtensions(registry, batch);
    registry.phase = 'initializing';
    try {
      for (const extension of pending) {
        if (extension.beforeUse) {
          // Keep the revision blocked if an earlier afterUse hook interrupts this batch.
          registry.extensions.set(extension.id, { revision: extension.revision, status: 'failed' });
          extension.beforeUse(runtime);
        }
      }
      // ECharts deduplicates native installers and accepts additional modules.
      if (nativeModules) {
        runtime.use(nativeModules);
      }
    } catch (error) {
      // Neither ECharts nor beforeUse hooks can roll back partial installation.
      registry.phase = 'failed';
      throw error;
    }
    for (const extension of pending) {
      const registration: Registration = { revision: extension.revision, status: 'registering' };
      registry.extensions.set(extension.id, registration);
      try {
        extension.afterUse?.(runtime);
        registration.status = 'ready';
      } catch (error) {
        // A failed hook can leave callbacks on this core. Never retry it.
        registration.status = 'failed';
        registry.phase = 'ready';
        throw error;
      }
    }
    registry.phase = 'ready';
  }

  install(extensions, modules);
  return { register: (extension: EChartsExtension) => install([extension]) };
}
