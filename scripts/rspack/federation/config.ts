import { ModuleFederationPlugin } from '@module-federation/enhanced/rspack';
import { DefinePlugin, type Configuration } from '@rspack/core';
import fs from 'node:fs';
import path from 'node:path';
import { merge } from 'webpack-merge';

import { DTS_FLAG, HOST_FLAG, HOST_NAME, REMOTE_ENTRY_ENV, REMOTE_ENTRY_FILE } from './constants.ts';
import exposed from './exposed-modules.json' with { type: 'json' };
import { FederationWorkersPlugin, WORKER_LAYER, workerAliases } from './workers.ts';

const grafanaRoot = path.resolve(import.meta.dirname, '../../..');

function isFlagOn(name: string): boolean {
  const value = process.env[name];
  return value !== undefined && value !== '' && value !== '0' && value !== 'false';
}

export function isFederationHost(): boolean {
  return isFlagOn(HOST_FLAG);
}

export function isDtsEnabled(): boolean {
  return isFlagOn(DTS_FLAG);
}

const EXTENSIONS = ['.ts', '.tsx', '.js', '.jsx', '.es6', '.json'];

// Resolves an `app/...` specifier to a file under public/, the way webpack's `public` module
// directory does. Returns undefined when nothing matches.
export function resolveAppModule(specifier: string, root = grafanaRoot): string | undefined {
  const base = path.join(root, 'public', specifier);
  const candidates = [
    base,
    ...EXTENSIONS.map((ext) => base + ext),
    ...EXTENSIONS.map((ext) => path.join(base, 'index' + ext)),
  ];
  const found = candidates.find((candidate) => fs.existsSync(candidate) && fs.statSync(candidate).isFile());
  return found && './' + path.relative(root, found).split(path.sep).join('/');
}

export function createExposes(specifiers: readonly string[] = exposed.specifiers, root = grafanaRoot) {
  const exposes: Record<string, string> = {};
  const unresolved: string[] = [];
  for (const specifier of specifiers) {
    const file = resolveAppModule(specifier, root);
    if (file) {
      exposes['./' + specifier] = file;
    } else {
      unresolved.push(specifier);
    }
  }
  if (unresolved.length > 0) {
    throw new Error(`[${HOST_FLAG}] Exposed modules that do not resolve under public/: ${unresolved.join(', ')}`);
  }
  return exposes;
}

// Packages the remote must share with the host as single instances, with the subpaths that
// The extensions import.
const SINGLETONS: Record<string, string[]> = {
  react: ['react/jsx-runtime'],
  'react-dom': ['react-dom/client'],
  'react-redux': [],
  '@reduxjs/toolkit': ['@reduxjs/toolkit/query', '@reduxjs/toolkit/query/react'],
  rxjs: [],
  '@emotion/css': [],
  '@emotion/react': [],
  'react-router-dom': [],
  'react-router-dom-v5-compat': [],
  '@grafana/data': [],
  '@grafana/ui': ['@grafana/ui/internal', '@grafana/ui/unstable'],
  '@grafana/runtime': ['@grafana/runtime/internal', '@grafana/runtime/unstable'],
  '@grafana/schema': [],
  '@grafana/scenes': [],
  '@grafana/i18n': [],
  '@grafana/e2e-selectors': [],
  // The extensions import these generated RTK Query clients. Each one injects endpoints into a shared
  // api slice, so the host store and the remote must hold the same instance under one reducerPath.
  '@grafana/api-clients': [
    '@grafana/api-clients/rtkq',
    '@grafana/api-clients/rtkq/rules.alerting/v0alpha1',
    '@grafana/api-clients/rtkq/historian.alerting/v0alpha1',
  ],
  '@grafana/assistant': [],
  '@grafana/llm': [],
  '@grafana/plugin-ui': [],
  // Own React context: a second copy would not see the host's provider.
  '@openfeature/react-sdk': [],
  'react-hook-form': [],
};

// The production config's `default` cache group splits every module by the set of chunk groups that contain it.
// Behind the entry's async import that yields over a thousand chunks, so small fragments are merged back.
export const DEFAULT_GROUP_MIN_SIZE = 250_000;

export function createShared(root = grafanaRoot) {
  const shared: Record<string, { singleton: true; requiredVersion: string; version: string }> = {};
  for (const [pkg, subpaths] of Object.entries(SINGLETONS)) {
    const manifest = path.join(root, 'node_modules', pkg, 'package.json');
    if (!fs.existsSync(manifest)) {
      console.warn(`[${HOST_FLAG}] ${pkg} is not installed at the repository root, not sharing it.`);
      continue;
    }
    // Workspace packages are declared as `workspace:*`, so the installed version is the only
    // concrete one. A caret range on a pre-release still accepts the same release line.
    const { version } = JSON.parse(fs.readFileSync(manifest, 'utf8'));
    for (const request of [pkg, ...subpaths]) {
      // An explicit version avoids a build warning for packages whose dist folder has no package.json.
      shared[request] = { singleton: true, requiredVersion: `^${version}`, version };
    }
  }
  return shared;
}

// Declarations are generated from the exposed modules and what they import. tsc-emit.mjs wraps tsc because the
// repository's `typescript` package has no `tsc` bin and tsc exits 1 on declaration-emit errors, which would
// otherwise stop the zip from being written. abortOnError keeps any remaining failure from failing the build.
export function createDtsOptions() {
  return {
    generateTypes: {
      tsConfigPath: path.resolve(import.meta.dirname, 'tsconfig.dts.json'),
      compilerInstance: `node ${path.resolve(import.meta.dirname, 'tsc-emit.mjs')}`,
      abortOnError: false,
    },
    consumeTypes: false,
  } as const;
}

export function createFederationPlugin(shared = createShared(), dts = isDtsEnabled()) {
  return new ModuleFederationPlugin({
    name: HOST_NAME,
    filename: REMOTE_ENTRY_FILE,
    exposes: createExposes(),
    shared,
    // The app is built as ES modules, so the container has to export init/get instead of assigning a
    // module-scoped var that no other script can read.
    library: { type: 'module' },
    shareStrategy: 'loaded-first',
    manifest: true,
    dts: dts ? createDtsOptions() : false,
    // The dev worker would generate the declarations a second time and keep the build process alive.
    ...(dts ? { dev: false } : {}),
  });
}

// Applied to the finished app config, so it also wins over the dev and prod overrides.
export function withFederationHost(config: Configuration): Configuration {
  if (!isFederationHost()) {
    return config;
  }

  // Rspack's SubresourceIntegrityPlugin leaves unresolved integrity placeholders in the federation
  // runtime chunks and fails the production build, so a federation build ships without SRI.
  const SRI_PLUGINS = ['SubresourceIntegrityPlugin', 'FeatureFlaggedSRIPlugin'];
  const withoutSri = {
    ...config,
    plugins: config.plugins?.filter((plugin) => !SRI_PLUGINS.includes(plugin?.constructor?.name ?? '')),
  };

  const shared = createShared();
  const sharedRequests = Object.keys(shared);

  return merge(withoutSri, {
    entry: {
      // Replaces the app entry with the boundary that registers the guard first.
      app: path.resolve(import.meta.dirname, 'entry.js'),
    },
    output: {
      uniqueName: HOST_NAME,
      // The container is an ES module (`library.type: 'module'`), and the production config's
      // array-push format wraps every entry chunk in a push() call, which cannot contain the
      // container's `export`. Dev already uses these values, so this is a no-op there.
      chunkFormat: 'module',
      chunkLoading: 'import',
    },
    optimization: {
      ...(config.mode === 'production'
        ? { splitChunks: { cacheGroups: { default: { minSize: DEFAULT_GROUP_MIN_SIZE } } } }
        : {}),
      // Without a shared runtime the container gets its own module cache, and a remote then sees a
      // second instance of every exposed module instead of the host's.
      runtimeChunk: 'single',
    },
    resolve: {
      alias: workerAliases(sharedRequests),
    },
    module: {
      // Puts each worker entry, and so everything it imports, in its own layer.
      rules: [{ dependency: 'worker', layer: WORKER_LAYER }],
    },
    plugins: [
      createFederationPlugin(shared),
      new FederationWorkersPlugin(sharedRequests),
      // Build-time because it needs no backend change. Without a URL the identifier stays undefined and
      // public/app/core/federation/remoteEntry.ts reports no remote.
      ...(process.env[REMOTE_ENTRY_ENV]
        ? [new DefinePlugin({ __GF_MF_REMOTE_ENTRY__: JSON.stringify(process.env[REMOTE_ENTRY_ENV]) })]
        : []),
    ],
  });
}
