import { useMemo } from 'react';

import { isVersionGtOrEq } from 'app/core/utils/version';

import { type CatalogPlugin, type Version } from '../types';

export type DocsVersion = { version: string; kind: 'docs' | 'newer-only' };

function getLatestCompatible(versions: Version[]): Version | undefined {
  return versions
    .filter((v) => v.isCompatible === true)
    .reduce<Version | undefined>(
      (latest, v) => (!latest || isVersionGtOrEq(v.version, latest.version) ? v : latest),
      undefined
    );
}

export function getDocsVersion(plugin?: CatalogPlugin): DocsVersion | null {
  const versions = plugin?.details?.versions;
  if (!plugin || plugin.isCore || !versions?.length) {
    return null;
  }

  const latestCompatible = getLatestCompatible(versions);

  // on Cloud a plugin counts as installed before this Grafana has loaded it, so there is no installed version yet
  if (!plugin.isInstalled || !plugin.installedVersion) {
    return latestCompatible?.hasDocumentation ? { version: latestCompatible.version, kind: 'docs' } : null;
  }

  const installed = versions.find((v) => v.version === plugin.installedVersion);
  if (!installed) {
    return null;
  }
  if (installed.hasDocumentation) {
    return { version: installed.version, kind: 'docs' };
  }
  if (
    latestCompatible?.hasDocumentation &&
    latestCompatible.version !== installed.version &&
    isVersionGtOrEq(latestCompatible.version, installed.version)
  ) {
    return { version: latestCompatible.version, kind: 'newer-only' };
  }
  return null;
}

export function useDocsVersion(plugin?: CatalogPlugin): DocsVersion | null {
  return useMemo(() => getDocsVersion(plugin), [plugin]);
}
