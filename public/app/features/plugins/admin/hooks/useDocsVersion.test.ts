import { type CatalogPlugin, type Version } from '../types';

import { getDocsVersion } from './useDocsVersion';

function version(v: string, overrides: Partial<Version> = {}): Version {
  return { version: v, createdAt: '2023-01-01', isCompatible: true, grafanaDependency: null, ...overrides };
}

function makePlugin(versions: Version[] | undefined, overrides: Partial<CatalogPlugin> = {}): CatalogPlugin {
  return {
    id: 'test-plugin',
    isCore: false,
    isInstalled: false,
    details: versions && { versions },
    ...overrides,
  } as CatalogPlugin;
}

describe('getDocsVersion', () => {
  it('returns null when there is no plugin', () => {
    expect(getDocsVersion(undefined)).toBeNull();
  });

  it('returns null for a core plugin', () => {
    const plugin = makePlugin([version('1.0.0', { hasDocumentation: true })], { isCore: true });
    expect(getDocsVersion(plugin)).toBeNull();
  });

  it('returns null when the plugin has no version details', () => {
    expect(getDocsVersion(makePlugin(undefined))).toBeNull();
  });

  describe('when the plugin is not installed', () => {
    it('returns the latest compatible version when it has docs, regardless of list order', () => {
      const plugin = makePlugin([
        version('1.0.0', { hasDocumentation: true }),
        version('1.2.0', { hasDocumentation: true }),
        version('1.1.0', { hasDocumentation: true }),
      ]);
      expect(getDocsVersion(plugin)).toEqual({ version: '1.2.0', kind: 'docs' });
    });

    it('ranks a release above its prerelease in either list order', () => {
      const release = version('1.2.0', { hasDocumentation: true });
      const prerelease = version('1.2.0-preview', { hasDocumentation: true });
      expect(getDocsVersion(makePlugin([release, prerelease]))).toEqual({ version: '1.2.0', kind: 'docs' });
      expect(getDocsVersion(makePlugin([prerelease, release]))).toEqual({ version: '1.2.0', kind: 'docs' });
    });

    it('skips a version that is not valid semver', () => {
      const plugin = makePlugin([
        version('latest', { hasDocumentation: true }),
        version('1.0.0', { hasDocumentation: true }),
      ]);
      expect(getDocsVersion(plugin)).toEqual({ version: '1.0.0', kind: 'docs' });
    });

    it('returns null when the latest compatible version has no docs but an older one does', () => {
      const plugin = makePlugin([version('1.1.0'), version('1.0.0', { hasDocumentation: true })]);
      expect(getDocsVersion(plugin)).toBeNull();
    });

    it('ignores a newer incompatible version that has docs', () => {
      const plugin = makePlugin([version('2.0.0', { isCompatible: false, hasDocumentation: true }), version('1.0.0')]);
      expect(getDocsVersion(plugin)).toBeNull();
    });

    it('treats a missing hasDocumentation as false', () => {
      expect(getDocsVersion(makePlugin([version('1.0.0')]))).toBeNull();
    });

    it('returns null when no version is compatible', () => {
      const plugin = makePlugin([version('1.0.0', { isCompatible: false, hasDocumentation: true })]);
      expect(getDocsVersion(plugin)).toBeNull();
    });
  });

  describe('when the plugin is installed', () => {
    const installed = { isInstalled: true, installedVersion: '1.0.0' };

    it('returns the installed version when it has docs even if a newer one also does', () => {
      const plugin = makePlugin(
        [version('1.1.0', { hasDocumentation: true }), version('1.0.0', { hasDocumentation: true })],
        installed
      );
      expect(getDocsVersion(plugin)).toEqual({ version: '1.0.0', kind: 'docs' });
    });

    it('does not treat a prerelease of the installed version as newer', () => {
      const plugin = makePlugin([version('1.0.0'), version('1.0.0-preview', { hasDocumentation: true })], installed);
      expect(getDocsVersion(plugin)).toBeNull();
    });

    it('returns newer-only when only the latest compatible version has docs', () => {
      const plugin = makePlugin([version('1.1.0', { hasDocumentation: true }), version('1.0.0')], installed);
      expect(getDocsVersion(plugin)).toEqual({ version: '1.1.0', kind: 'newer-only' });
    });

    it('uses the latest compatible version when the installed version is not known yet', () => {
      const plugin = makePlugin([version('1.1.0', { hasDocumentation: true }), version('1.0.0')], {
        isInstalled: true,
        installedVersion: undefined,
      });
      expect(getDocsVersion(plugin)).toEqual({ version: '1.1.0', kind: 'docs' });
    });

    it('returns null when the installed version is not in the version list', () => {
      const plugin = makePlugin([version('1.1.0', { hasDocumentation: true })], installed);
      expect(getDocsVersion(plugin)).toBeNull();
    });

    it('returns null when only an incompatible newer version has docs', () => {
      const plugin = makePlugin(
        [version('2.0.0', { isCompatible: false, hasDocumentation: true }), version('1.0.0')],
        installed
      );
      expect(getDocsVersion(plugin)).toBeNull();
    });

    it('returns null when the latest compatible version with docs is older than the installed one', () => {
      const plugin = makePlugin(
        [
          version('2.0.0', { isCompatible: false }),
          version('0.9.0', { hasDocumentation: true }),
          version('1.0.0', { isCompatible: false }),
        ],
        installed
      );
      expect(getDocsVersion(plugin)).toBeNull();
    });

    it('returns null when neither version has docs', () => {
      const plugin = makePlugin([version('1.1.0'), version('1.0.0')], installed);
      expect(getDocsVersion(plugin)).toBeNull();
    });
  });
});
