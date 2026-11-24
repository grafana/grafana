import fs from 'node:fs';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';

import {
  createDtsOptions,
  createFederationPlugin,
  createShared,
  DEFAULT_GROUP_MIN_SIZE,
  isDtsEnabled,
  withFederationHost,
} from './config.ts';
import { DTS_FLAG, HOST_FLAG } from './constants.ts';

describe('createShared', () => {
  it('keeps every shared package a singleton', () => {
    expect(Object.values(createShared()).every((entry) => entry.singleton)).toBe(true);
  });

  it('does not load shared packages eagerly, which ships about 1.3 MB more per page than it saves', () => {
    expect(Object.values(createShared()).some((entry) => 'eager' in entry)).toBe(false);
  });
});

describe('withFederationHost split chunks', () => {
  const original = process.env[HOST_FLAG];
  beforeEach(() => {
    process.env[HOST_FLAG] = '1';
  });
  afterEach(() => {
    if (original === undefined) {
      delete process.env[HOST_FLAG];
    } else {
      process.env[HOST_FLAG] = original;
    }
  });

  it('raises the minimum size of the default cache group in production, keeping the existing group settings', () => {
    const result = withFederationHost({
      mode: 'production',
      optimization: { splitChunks: { cacheGroups: { default: { priority: -20, minChunks: 1 } } } },
    });

    expect(result.optimization?.splitChunks).toMatchObject({
      cacheGroups: { default: { priority: -20, minChunks: 1, minSize: DEFAULT_GROUP_MIN_SIZE } },
    });
  });

  it('leaves the development split chunks alone', () => {
    const result = withFederationHost({ mode: 'development' });

    expect(result.optimization?.splitChunks).toBeUndefined();
  });
});

describe('declaration generation', () => {
  const original = process.env[DTS_FLAG];
  afterEach(() => {
    if (original === undefined) {
      delete process.env[DTS_FLAG];
    } else {
      process.env[DTS_FLAG] = original;
    }
  });

  // The plugin keeps the options it was constructed with, which is the only place to read the dts setting back.
  const dtsOf = (plugin: ReturnType<typeof createFederationPlugin>) =>
    (plugin as unknown as { _options: { dts: unknown; dev?: unknown } })._options;

  it('is off unless GF_MF_DTS is set to a truthy value', () => {
    delete process.env[DTS_FLAG];
    expect(isDtsEnabled()).toBe(false);
    for (const value of ['', '0', 'false']) {
      process.env[DTS_FLAG] = value;
      expect(isDtsEnabled()).toBe(false);
    }
    process.env[DTS_FLAG] = '1';
    expect(isDtsEnabled()).toBe(true);
  });

  it('leaves the plugin without declaration generation by default', () => {
    delete process.env[DTS_FLAG];
    const options = dtsOf(createFederationPlugin());
    expect(options.dts).toBe(false);
    expect(options).not.toHaveProperty('dev');
  });

  it('generates declarations through the wrapper and the dedicated tsconfig when switched on', () => {
    const options = dtsOf(createFederationPlugin(createShared(), true));
    expect(options.dts).toEqual(createDtsOptions());
    // The dev worker would generate the declarations again and keep the build process alive.
    expect(options.dev).toBe(false);

    const { tsConfigPath, compilerInstance } = createDtsOptions().generateTypes;
    expect(fs.existsSync(tsConfigPath)).toBe(true);
    expect(fs.existsSync(compilerInstance.replace(/^node /, ''))).toBe(true);
  });
});
