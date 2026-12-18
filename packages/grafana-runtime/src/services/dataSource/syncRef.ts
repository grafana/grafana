import { type DataSourceRef, type ScopedVars, getDataSourceRef } from '@grafana/data';

import { isExpressionReference } from '../../utils/expressionRef';
import { getDataSourceSrv } from '../dataSourceSrv';

import { awaitFill, getCachedSettings } from './cache';
import { FALLBACK_TO_LEGACY_REF_WARNING } from './constants';
import { getExpressionDataSourceSettings } from './expressionDs';
import { describeRef, logDataSourceWarning } from './logging';
import { resolveRef } from './resolveRef';

/**
 * Resolve a data source ref synchronously against the data source cache, returning the
 * {@link DataSourceRef} that `getDataSourceRef(getDataSourceSrv().getInstanceSettings(ref))`
 * returns today. Accepts the same refs as the legacy lookup: a uid, name or numeric id; `null`,
 * `undefined` or `'default'` for the default data source; a type-only ref; expression refs.
 *
 * A templated ref keeps the raw variable as its uid (`'$ds'` resolves to `{ uid: '$ds', type }`),
 * so a caller that persists the result never bakes in the variable's current value. Unlike the
 * legacy lookup, this also resolves a variable inside the string (`logs-${stage}-loki`), so such a
 * ref gains a `type`.
 *
 * The MT cache fills asynchronously, so a lookup can miss until the fill has finished. A miss
 * falls back to the legacy `DataSourceSrv` and logs a warning. Callers that can wait should call
 * {@link waitForDataSourceCacheFill} first.
 *
 * Exists only for the legacy dashboard migrator and similar sync callers that cannot await.
 * Everything else should use the async lookups.
 *
 * @internal
 */
export function getDataSourceRefSync(
  ref: DataSourceRef | string | null | undefined,
  scopedVars?: ScopedVars
): DataSourceRef | undefined {
  return lookupRef(ref, scopedVars) ?? getRefFallback(ref, scopedVars);
}

/**
 * Wait until the data source cache is filled, so {@link getDataSourceRefSync} hits the cache.
 * Never rejects: without a user session, or when the fill fails, it resolves and lookups take the
 * legacy fallback instead. The cache logs a failed fill itself.
 *
 * Exists only for the legacy dashboard migrator and similar sync callers.
 *
 * @internal
 */
export async function waitForDataSourceCacheFill(): Promise<void> {
  try {
    await awaitFill();
  } catch {
    // Already logged by the cache; callers carry on with the fallback.
  }
}

function lookupRef(
  ref: DataSourceRef | string | null | undefined,
  scopedVars: ScopedVars | undefined
): DataSourceRef | undefined {
  if (isExpressionReference(ref)) {
    const settings = getExpressionDataSourceSettings();
    return settings ? getDataSourceRef(settings) : undefined;
  }

  const resolved = resolveRef(ref, scopedVars);
  if (!resolved) {
    return undefined;
  }

  const { item, templated } = resolved;
  // Legacy refs carry the instance's apiVersion. Only the settings layer has it; boot data always
  // preloads it, so this reads what is cached and never loads.
  const apiVersion = getCachedSettings(item.uid)?.apiVersion;
  return getDataSourceRef({ uid: templated ?? item.uid, type: item.type, apiVersion });
}

/**
 * Last resort while the legacy `DataSourceSrv` still exists. Delete this (and its call site)
 * once `DataSourceSrv` is gone.
 */
function getRefFallback(
  ref: DataSourceRef | string | null | undefined,
  scopedVars: ScopedVars | undefined
): DataSourceRef | undefined {
  const legacy = getDataSourceSrv()?.getInstanceSettings(ref, scopedVars);
  if (!legacy) {
    return undefined;
  }
  logDataSourceWarning(FALLBACK_TO_LEGACY_REF_WARNING, { ref: describeRef(ref) });
  return getDataSourceRef(legacy);
}
