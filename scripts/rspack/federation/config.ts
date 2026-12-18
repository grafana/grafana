import { ModuleFederationPlugin } from '@module-federation/enhanced/rspack';
import type { Configuration } from '@rspack/core';

import { HOST_FLAG, HOST_NAME, REMOTE_ENTRY_FILE } from './constants.ts';
import { FederationWorkersPlugin } from './workers.ts';

export function isFederationHost(): boolean {
  const value = process.env[HOST_FLAG];
  return value !== undefined && value !== '' && value !== '0' && value !== 'false';
}

// `eager` bundles the packages into the entry chunks, so the app can import them synchronously without an async
// boundary, and they load with the page and are listed in the assets manifest.
// Without an explicit range the plugin derives `requiredVersion` from a nested package that depends on react and
// records ranges such as ^0.14.0 or ^16.8 in the manifest. Update these with the React major version.
export const shared = {
  react: { singleton: true, eager: true, requiredVersion: '^19.0.0' },
  'react-dom': { singleton: true, eager: true, requiredVersion: '^19.0.0' },
};

export const federationOptions = {
  name: HOST_NAME,
  filename: REMOTE_ENTRY_FILE,
  // Emits mf-manifest.json and mf-stats.json next to the container.
  manifest: true,
  dts: false,
  // Reuses shared packages that are already loaded and loads remotes on demand. The default, version-first, loads
  // every remote entry at startup to pick the highest shared version, so one unreachable remote can break the boot.
  shareStrategy: 'loaded-first' as const,
  shared,
};

export function createFederationPlugin() {
  return new ModuleFederationPlugin(federationOptions);
}

// Applied to the finished app config, so it also wins over the dev and prod overrides.
export function withFederationHost(config: Configuration): Configuration {
  if (!isFederationHost()) {
    return config;
  }
  return { ...config, plugins: [...(config.plugins ?? []), createFederationPlugin(), new FederationWorkersPlugin()] };
}
