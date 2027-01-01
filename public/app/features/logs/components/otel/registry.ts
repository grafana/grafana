import { lastValueFrom } from 'rxjs';

import { config, getBackendSrv, isAppPluginEnabled } from '@grafana/runtime';

const OTEL_SCHEMA_REGISTRY_PLUGIN_ID = 'grafana-otelschemaregistry-app';

interface LookupResponse {
  attributes?: Record<string, Array<{ name: string; namespace?: string }>>;
}

/**
 * Registry namespace per observed attribute name. A null entry means the registry was asked and could not give a
 * single answer for the name.
 */
const namespaces = new Map<string, string | null>();
const inFlight = new Set<string>();
/** Names whose lookup failed. They are not asked for again, and have no namespace so the built-in categories apply. */
const failed = new Set<string>();
let registryAvailable: Promise<boolean> | undefined;

function isRegistryAvailable(): Promise<boolean> {
  registryAvailable ??= isAppPluginEnabled(OTEL_SCHEMA_REGISTRY_PLUGIN_ID);
  return registryAvailable;
}

async function lookupAttributes(names: string[]): Promise<LookupResponse> {
  const response = await lastValueFrom(
    getBackendSrv().fetch<LookupResponse>({
      url: `/apis/otelschemaregistry.ext.grafana.app/v0alpha1/namespaces/${encodeURIComponent(config.namespace)}/lookup`,
      method: 'POST',
      data: { attributes: names, fields: ['namespace'] },
      showErrorAlert: false,
    })
  );
  return response.data;
}

function toNamespace(candidates: Array<{ namespace?: string }> | undefined): string | null {
  const found = new Set(candidates?.map((candidate) => candidate.namespace).filter(Boolean));
  // Lossy aliases can match several definitions, which are possibilities and not proof of a namespace.
  return found.size === 1 ? ([...found][0] ?? null) : null;
}

/**
 * Returns the semantic convention namespace of an attribute, null when the registry does not know it, or undefined
 * when the registry has no answer (not installed or disabled, lookup failed or not finished). Reads synchronously so that
 * consumers never render a different grouping after the first paint.
 */
export function getRegistryNamespace(name: string): string | null | undefined {
  return namespaces.get(name);
}

/**
 * Resolves the namespaces of the given attribute names ahead of time. It is a no-op unless the OTel Schema
 * Registry plugin is installed and enabled, and a failed lookup is remembered so the names are not requested again.
 */
export async function prefetchRegistryNamespaces(names: Iterable<string>): Promise<void> {
  const unique = [...new Set(names)];
  if (!unique.length || !(await isRegistryAvailable())) {
    return;
  }

  // Checked after waiting, so that concurrent calls do not both request the same names.
  const missing = unique.filter((name) => !namespaces.has(name) && !inFlight.has(name) && !failed.has(name));
  if (!missing.length) {
    return;
  }

  missing.forEach((name) => inFlight.add(name));
  try {
    const response = await lookupAttributes(missing);
    missing.forEach((name) => namespaces.set(name, toNamespace(response.attributes?.[name])));
  } catch {
    missing.forEach((name) => failed.add(name));
  } finally {
    missing.forEach((name) => inFlight.delete(name));
  }
}
