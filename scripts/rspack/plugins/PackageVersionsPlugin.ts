import rspack, { type Compiler } from '@rspack/core';
import { readFileSync } from 'node:fs';

// rspack exposes these as properties of the default export
const { sources, Compilation } = rspack;

export const PACKAGE_VERSIONS_FILE = 'fe-package-versions.json';

const SCHEMA_VERSION = 1;

interface PackageVersionsPluginOptions {
  // package name -> path to that package's package.json
  packages: Record<string, string>;
}

// a build without the file is worse than a failed build: tools would fall back to guessing the version
function readVersion(packageName: string, packageJsonPath: string): string {
  let manifest: unknown;
  try {
    manifest = JSON.parse(readFileSync(packageJsonPath, 'utf8'));
  } catch (error) {
    throw new Error(`PackageVersionsPlugin: could not read the package.json of ${packageName} at ${packageJsonPath}`, {
      cause: error,
    });
  }

  if (
    typeof manifest !== 'object' ||
    manifest === null ||
    !('version' in manifest) ||
    typeof manifest.version !== 'string' ||
    manifest.version === ''
  ) {
    throw new Error(`PackageVersionsPlugin: the package.json of ${packageName} has no version`);
  }
  return manifest.version;
}

// emits fe-package-versions.json into the build output, so tools can read which version of the independently
// released frontend packages a Grafana build was made with. emitting it as a build asset (rather than writing
// to public/ as a side effect) keeps it tracked: it survives output.clean and rides the same asset pipeline
// that uploads the bundles to the CDN.
export default class PackageVersionsPlugin {
  private json = '';
  private readonly options: PackageVersionsPluginOptions;

  constructor(options: PackageVersionsPluginOptions) {
    this.options = options;
  }

  private generate(): string {
    const packages: Record<string, string> = {};
    for (const [name, packageJsonPath] of Object.entries(this.options.packages)) {
      packages[name] = readVersion(name, packageJsonPath);
    }
    return `${JSON.stringify({ schemaVersion: SCHEMA_VERSION, packages }, null, 2)}\n`;
  }

  apply(compiler: Compiler): void {
    // one-shot builds: read the versions once before the build runs
    compiler.hooks.beforeRun.tap('PackageVersionsPlugin', () => {
      this.json = this.generate();
    });

    // watch mode: reading a few small files is cheap, so read them again on every rebuild
    compiler.hooks.watchRun.tap('PackageVersionsPlugin', () => {
      this.json = this.generate();
    });

    compiler.hooks.thisCompilation.tap('PackageVersionsPlugin', (compilation) => {
      compilation.hooks.processAssets.tap(
        { name: 'PackageVersionsPlugin', stage: Compilation.PROCESS_ASSETS_STAGE_ADDITIONAL },
        () => {
          compilation.emitAsset(PACKAGE_VERSIONS_FILE, new sources.RawSource(this.json));
        }
      );
    });
  }
}
