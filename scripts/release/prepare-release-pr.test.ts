import { describe, expect, it } from 'vitest';

import type { IndependentPackage } from './lib/independent-packages.mjs';
import { findMissingTag, formatNewVersions, hasNewVersion } from './prepare-release-pr.mjs';

const pluginCompat: IndependentPackage = {
  name: '@grafana/plugin-compat',
  manifestPath: 'packages/grafana-plugin-compat/package.json',
};
const other: IndependentPackage = {
  name: '@grafana/other',
  manifestPath: 'packages/grafana-other/package.json',
};

const versions = { [pluginCompat.manifestPath]: '0.11.0', [other.manifestPath]: '1.0.0' };

describe('findMissingTag', () => {
  it('finds nothing when the tag of the version on disk exists for every package', () => {
    const existing = ['@grafana/plugin-compat@0.11.0', '@grafana/other@1.0.0'];

    expect(findMissingTag([pluginCompat, other], versions, existing)).toBeUndefined();
  });

  it('reports the tag of the version that is on disk when it does not exist', () => {
    expect(findMissingTag([pluginCompat], versions, [])).toEqual({
      name: '@grafana/plugin-compat',
      version: '0.11.0',
      tag: '@grafana/plugin-compat@0.11.0',
    });
  });

  it('does not accept the tag of another version', () => {
    expect(findMissingTag([pluginCompat], versions, ['@grafana/plugin-compat@0.10.0'])?.tag).toBe(
      '@grafana/plugin-compat@0.11.0'
    );
  });

  it('reports a package whose tag is missing even when the others have theirs', () => {
    const existing = ['@grafana/plugin-compat@0.11.0'];

    expect(findMissingTag([pluginCompat, other], versions, existing)?.tag).toBe('@grafana/other@1.0.0');
  });
});

describe('hasNewVersion', () => {
  it('is true when at least one package got a new version', () => {
    const fromNx = { [pluginCompat.name]: { newVersion: '0.12.0' }, [other.name]: { newVersion: null } };

    expect(hasNewVersion([pluginCompat, other], fromNx)).toBe(true);
  });

  it('is false when no package got a new version', () => {
    expect(hasNewVersion([pluginCompat], { [pluginCompat.name]: { newVersion: null } })).toBe(false);
  });

  it('ignores projects that Nx returns but that are not independent packages', () => {
    const fromNx = { [pluginCompat.name]: { newVersion: null }, '@grafana/data': { newVersion: '13.5.0' } };

    expect(hasNewVersion([pluginCompat], fromNx)).toBe(false);
  });

  it('is false when Nx returned nothing for the package', () => {
    expect(hasNewVersion([pluginCompat], {})).toBe(false);
  });
});

describe('formatNewVersions', () => {
  it('lists the old and the new version of each package that got a new version', () => {
    const fromNx = {
      [pluginCompat.name]: { currentVersion: '0.13.0', newVersion: '0.14.0' },
      [other.name]: { currentVersion: '1.0.0', newVersion: '1.0.1' },
    };

    expect(formatNewVersions([pluginCompat, other], fromNx)).toBe(
      '- `@grafana/plugin-compat`: 0.13.0 → 0.14.0\n- `@grafana/other`: 1.0.0 → 1.0.1\n'
    );
  });

  it('leaves out packages without a new version and projects that are not independent packages', () => {
    const fromNx = {
      [pluginCompat.name]: { currentVersion: '0.13.0', newVersion: '0.13.1' },
      [other.name]: { currentVersion: '1.0.0', newVersion: null },
      '@grafana/data': { currentVersion: '13.4.0', newVersion: '13.5.0' },
    };

    expect(formatNewVersions([pluginCompat, other], fromNx)).toBe('- `@grafana/plugin-compat`: 0.13.0 → 0.13.1\n');
  });
});
