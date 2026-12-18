import { ModuleFederationPlugin } from '@module-federation/enhanced/rspack';
import type { Configuration } from '@rspack/core';
import fs from 'node:fs';
import path from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { federationOptions, isFederationHost, shared, withFederationHost } from './config.ts';
import { HOST_FLAG, HOST_NAME } from './constants.ts';
import { FederationWorkersPlugin } from './workers.ts';

const rootDir = path.resolve(import.meta.dirname, '../../..');

function createConfig(): Configuration {
  return { entry: { app: './public/app/index.ts' }, plugins: [{ apply: () => {} }] };
}

describe('isFederationHost', () => {
  afterEach(() => {
    vi.unstubAllEnvs();
  });

  it.each(['', '0', 'false'])('is off when %j', (value) => {
    vi.stubEnv(HOST_FLAG, value);
    expect(isFederationHost()).toBe(false);
  });

  it('is off when unset', () => {
    vi.stubEnv(HOST_FLAG, undefined);
    expect(isFederationHost()).toBe(false);
  });

  it('is on for any other value', () => {
    vi.stubEnv(HOST_FLAG, '1');
    expect(isFederationHost()).toBe(true);
  });
});

describe('withFederationHost', () => {
  afterEach(() => {
    vi.unstubAllEnvs();
  });

  it('returns the very same config object when the flag is off', () => {
    vi.stubEnv(HOST_FLAG, '');
    const config = createConfig();
    expect(withFederationHost(config)).toBe(config);
  });

  it('appends the federation plugin and keeps the entry and existing plugins when the flag is on', () => {
    vi.stubEnv(HOST_FLAG, '1');
    const config = createConfig();
    const result = withFederationHost(config);

    expect(result.entry).toBe(config.entry);
    expect(result.plugins).toHaveLength(3);
    expect(result.plugins?.[0]).toBe(config.plugins?.[0]);
    expect(result.plugins?.[1]).toBeInstanceOf(ModuleFederationPlugin);
    expect(result.plugins?.[2]).toBeInstanceOf(FederationWorkersPlugin);
  });

  it('does not change the config it was given', () => {
    vi.stubEnv(HOST_FLAG, '1');
    const config = createConfig();
    withFederationHost(config);
    expect(config.plugins).toHaveLength(1);
  });
});

describe('federationOptions', () => {
  it('names the container so that consumers can address it', () => {
    expect(federationOptions.name).toBe(HOST_NAME);
    expect(HOST_NAME).toBe('grafana-core');
  });

  it('loads shared packages that are already loaded first, so an unreachable remote cannot block the boot', () => {
    expect(federationOptions.shareStrategy).toBe('loaded-first');
  });

  it('emits a manifest and no type declarations', () => {
    expect(federationOptions.manifest).toBe(true);
    expect(federationOptions.dts).toBe(false);
  });
});

describe('shared packages', () => {
  it.each(Object.keys(shared))('shares %s as an eager singleton', (name) => {
    expect(shared[name as keyof typeof shared]).toMatchObject({ singleton: true, eager: true });
  });

  // The ranges are hardcoded, so a React major bump has to update them.
  it.each(Object.keys(shared))('requires the installed major version of %s', (name) => {
    const { version } = JSON.parse(fs.readFileSync(path.join(rootDir, 'node_modules', name, 'package.json'), 'utf8'));
    const major = version.split('.')[0];
    expect(shared[name as keyof typeof shared].requiredVersion).toBe(`^${major}.0.0`);
  });
});
