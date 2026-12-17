import type { Configuration } from '@rspack/core';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

import PackageVersionsPlugin from './PackageVersionsPlugin.ts';
import { compile, readAssets } from './testUtils.ts';

const OUTPUT_PATH = '/dist';
const OUTPUT_FILE = 'fe-package-versions.json';
const FIXTURE_DIR = path.join(import.meta.dirname, '__fixtures__', 'package-versions');
const UI_PACKAGE_JSON = path.join(FIXTURE_DIR, 'grafana-ui.package.json');

function createConfig(packages: Record<string, string>): Configuration {
  return {
    context: FIXTURE_DIR,
    entry: { app: './index.js' },
    mode: 'production',
    devtool: false,
    // Explicit target so the compilation doesn't depend on the repo's .browserslistrc.
    target: ['web', 'es2022'],
    output: { path: OUTPUT_PATH, filename: '[name].js' },
    plugins: [new PackageVersionsPlugin({ packages })],
  };
}

async function build(packages: Record<string, string>): Promise<Record<string, string>> {
  const { outputFs } = await compile(createConfig(packages));
  return readAssets(outputFs, OUTPUT_PATH);
}

describe('PackageVersionsPlugin', () => {
  it('emits the version of each package into the build output', async () => {
    const assets = await build({ '@grafana/ui': UI_PACKAGE_JSON });

    expect(JSON.parse(assets[OUTPUT_FILE])).toEqual({
      schemaVersion: 1,
      packages: { '@grafana/ui': '100.2.0' },
    });
  });
});
