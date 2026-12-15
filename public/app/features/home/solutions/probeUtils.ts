import { memoize } from 'micro-memoize';
import { fromEvent, lastValueFrom, type Observable, throwError } from 'rxjs';
import { map, mergeMap, takeUntil } from 'rxjs/operators';

import { type DataSourceInstanceListItem } from '@grafana/data';
import {
  DataSourceWithBackend,
  getBackendSrv,
  getDataSourceInstance,
  getDataSourceInstanceList,
  getDefaultDataSourceInstanceListItem,
} from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';

/**
 * A lazily-started, shared solution fact derived from the solution's datasource: the first read
 * resolves the datasource and starts `fetch`; every reader shares that one run. No datasource
 * (solution not live) reads as null without starting the query.
 */
export function datasourceFact<T>(
  datasource: () => Promise<DataSourceInstanceListItem | null>,
  fetch: (ds: DataSourceInstanceListItem) => Promise<T | null>,
  {
    retryOnError = false,
  }: {
    /** Evict rejections so a later reader retries instead of sharing the cached failure. */
    retryOnError?: boolean;
  } = {}
): () => Promise<T | null> {
  return memoize(
    async () => {
      const ds = await datasource();
      return ds ? fetch(ds) : null;
    },
    { async: retryOnError }
  );
}

/** Cap the probe fan-out: only the first N candidates (in priority order) are probed per page load. */
export const MAX_PROBED_DATASOURCES = 10;

// Probes gate homepage cards: 10s outlasts a slow-but-alive datasource without stalling the region.
export const PROBE_TIMEOUT_MS = 10_000;

/** One shared probe resolution per TTL window; a later home visit re-resolves after datasource changes. */
export const PROBE_TTL_MS = 60_000;

// ponytail: 3s /health cutoff (drilldown's) — suspected too tight for OPS-scale instances; revisit as follow-up.
export const HEALTH_CHECK_TIMEOUT_MS = 3000;

// Batches bound the probes each scan has in flight. BackendSrv dispatches at most five data
// requests at once (http2Enabled is false behind a load balancer) and every in-flight request
// counts against those slots, so an unbounded fan-out starves the proxy-routed probes and card
// stats, and a probe queued there burns its timeout unsent. Five covers MAX_PROBED_DATASOURCES in
// two rounds that fit SIGNAL_BUDGET_MS. The bound is per scan, not across the homepage's
// concurrent scans.
const PROBE_BATCH_SIZE = 5;

// Grafana Cloud's utility datasources — never where product data lives. Prometheus utilities
// (billing/ML) carry exact unprefixed names; Loki utilities (query logs, alert history) are
// provisioned with stack-prefixed names (grafanacloud-<slug>-usage-insights) over stable
// unprefixed uids, so the name check matches both forms.
const CLOUD_UTILITY_DATASOURCE_NAMES: ReadonlySet<string> = new Set(['grafanacloud-usage', 'grafanacloud-ml-metrics']);
const CLOUD_UTILITY_LOKI_NAME_PATTERN = /^grafanacloud-(.+-)?(usage-insights|alert-state-history)$/;
function isCloudUtilityDatasourceName(name: string): boolean {
  return CLOUD_UTILITY_DATASOURCE_NAMES.has(name) || CLOUD_UTILITY_LOKI_NAME_PATTERN.test(name);
}

/** Backend-capable datasource instance for `uid`, or null when it cannot serve resource calls. */
export async function resolveBackendInstance(uid: string): Promise<DataSourceWithBackend | null> {
  const instance = await getDataSourceInstance({ uid });
  return instance instanceof DataSourceWithBackend ? instance : null;
}

/**
 * GET through the classic datasource proxy, deadline-bounded, never toasts. Some datasource
 * backends (e.g. Tempo) serve their HTTP API only here, not on the resource router. An abort
 * also unsubscribes, so a request still queued in BackendSrv leaves the queue unsent.
 */
export async function probeProxyGet<T>(
  uid: string,
  path: string,
  params: Record<string, unknown>,
  timeoutMs = PROBE_TIMEOUT_MS,
  signal?: AbortSignal
): Promise<T> {
  const url = `/api/datasources/proxy/uid/${encodeURIComponent(uid)}/${path}`;
  return withDeadline(timeoutMs, signal, (s) =>
    lastValueFrom(
      getBackendSrv()
        .fetch<T>({ url, params, method: 'GET', showErrorAlert: false, abortSignal: s })
        .pipe(
          map((res) => res.data),
          takeUntil(abortNotifier(s))
        )
    )
  );
}

// A request on the datasource's resource router, deadline-bounded. Null when the datasource has no backend.
// The instance lookup is an ordinary promise, so a deadline or abort during it must not issue the request
// afterwards.
async function probeResource<T>(
  uid: string,
  timeoutMs: number,
  signal: AbortSignal | undefined,
  request: (instance: DataSourceWithBackend, signal: AbortSignal) => Promise<T>
): Promise<T | null> {
  return withDeadline(timeoutMs, signal, async (s) => {
    const instance = await resolveBackendInstance(uid);
    return !instance || s.aborted ? null : request(instance, s);
  });
}

/**
 * GET on the datasource's resource router, deadline-bounded, never toasts. Null when the datasource
 * has no backend.
 */
export function probeResourceGet<T>(
  uid: string,
  path: string,
  params: Record<string, unknown>,
  timeoutMs = PROBE_TIMEOUT_MS,
  signal?: AbortSignal
): Promise<T | null> {
  return probeResource(uid, timeoutMs, signal, (instance, s) =>
    instance.getResource<T>(path, params, { showErrorAlert: false, abortSignal: s })
  );
}

/**
 * POST on the datasource's resource router, deadline-bounded, never toasts. Null when the datasource
 * has no backend.
 */
export function probeResourcePost<T>(
  uid: string,
  path: string,
  body: object,
  timeoutMs = PROBE_TIMEOUT_MS,
  signal?: AbortSignal
): Promise<T | null> {
  return probeResource(uid, timeoutMs, signal, (instance, s) =>
    instance.postResource<T>(path, body, { showErrorAlert: false, abortSignal: s })
  );
}

/**
 * Runs `work` with a signal that aborts when `parent` aborts or after `ms`, whichever comes first,
 * so a deadline cancels the request rather than only releasing the caller. The deadline always
 * rejects with the timeout error, even when `work` ignores its signal or settles in reaction to
 * the abort. A parent abort is only forwarded: work that honors the signal rejects on its own,
 * work that ignores it runs to the deadline.
 *
 * Known gap, accepted: BackendSrv honors `abortSignal` only until response headers arrive, so a
 * `get`/`getResource` whose body stalls afterwards keeps its fetch-queue slot until the server
 * finishes. Probe bodies are small JSON, so headers and body normally arrive together.
 */
export async function withDeadline<T>(
  ms: number,
  parent: AbortSignal | undefined,
  work: (signal: AbortSignal) => Promise<T>
): Promise<T> {
  const controller = new AbortController();
  const forward = () => controller.abort();
  if (parent?.aborted) {
    forward();
  } else {
    parent?.addEventListener('abort', forward);
  }
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    return await Promise.race([
      work(controller.signal),
      new Promise<never>((_, reject) => {
        timer = setTimeout(() => {
          // Reject first: an abort listener may settle `work` synchronously and would otherwise win the race.
          reject(new Error(`Probe timed out after ${ms}ms`));
          controller.abort();
        }, ms);
      }),
    ]);
  } finally {
    clearTimeout(timer);
    parent?.removeEventListener('abort', forward);
  }
}

/**
 * Errors with an AbortError when `signal` aborts — immediately if it already has. As a `takeUntil`
 * notifier it is subscribed before the source, so an already-aborted signal never starts the work,
 * and unsubscribing the source tears it down (for BackendSrv: a queued entry leaves the fetch queue).
 */
export function abortNotifier(signal: AbortSignal): Observable<never> {
  const abortError = () => throwError(() => new DOMException('Request aborted', 'AbortError'));
  return signal.aborted ? abortError() : fromEvent(signal, 'abort').pipe(mergeMap(abortError));
}

export interface TtlCachedPromise<T> {
  get(): Promise<T>;
  reset(): void;
}

/** Owns the cached promise + timestamp in a closure so no module-level binding is mutated. */
export function createTtlCachedPromise<T>(fn: () => Promise<T>, ttlMs: number): TtlCachedPromise<T> {
  let cached: Promise<T> | undefined;
  let cachedAt = 0;
  return {
    get() {
      if (!cached || Date.now() - cachedAt > ttlMs) {
        cachedAt = Date.now();
        const next: Promise<T> = fn().catch((err) => {
          // A transient rejection must not poison the cache for a whole TTL window.
          if (cached === next) {
            cached = undefined;
          }
          throw err;
        });
        cached = next;
      }
      return cached;
    },
    reset() {
      cached = undefined;
      cachedAt = 0;
    },
  };
}

export interface TtlCachedValue<T> extends TtlCachedPromise<T> {
  /** What the promise last resolved to; undefined until it first has, and after a reset. */
  peek(): T | undefined;
  /** Calls `onChange` whenever `peek()` starts returning another value. Returns the unsubscribe. */
  subscribe(onChange: () => void): () => void;
}

/**
 * A TTL-cached promise whose resolved value can also be read without waiting, e.g. through
 * useSyncExternalStore: a render that comes after the first answer has it at once. A refresh keeps
 * the last value until the next one resolves.
 */
export function createTtlCachedValue<T>(fn: () => Promise<T>, ttlMs: number): TtlCachedValue<T> {
  let value: T | undefined;
  const listeners = new Set<() => void>();
  const set = (next: T | undefined) => {
    if (next !== value) {
      value = next;
      listeners.forEach((onChange) => onChange());
    }
  };
  const cached = createTtlCachedPromise(async () => {
    const resolved = await fn();
    set(resolved);
    return resolved;
  }, ttlMs);
  return {
    get: cached.get,
    reset() {
      cached.reset();
      set(undefined);
    },
    peek: () => value,
    subscribe(onChange) {
      listeners.add(onChange);
      return () => {
        listeners.delete(onChange);
      };
    },
  };
}

/** Probe candidates of `type`, default first. Cloud utilities and `excludeUids` never qualify: platform telemetry must not settle a product-data probe. */
export async function listProbeCandidates(
  type: string,
  excludeUids?: ReadonlySet<string>
): Promise<DataSourceInstanceListItem[]> {
  const list = await getDataSourceInstanceList({
    type,
    // Reject the -- Grafana -- builtin by meta.id; a ds.type check would drop alias datasources.
    filter: (ds) => ds.meta.id !== 'grafana',
  });
  const pool = list.filter((ds) => !excludeUids?.has(ds.uid) && !isCloudUtilityDatasourceName(ds.name));
  const def = await getDefaultDataSourceInstanceListItem(pool);
  return def ? [def, ...pool.filter((ds) => ds !== def)] : pool;
}

const healthCache = new Map<string, TtlCachedPromise<boolean>>();

/**
 * Whether /health reports OK for `uid`, shared by every scan that meets the datasource within the
 * TTL window. Rejections and the 3s cutoff read as unhealthy and are cached like any answer; each
 * health check owns its cutoff, which cancels the request.
 */
export function isDatasourceHealthy(uid: string): Promise<boolean> {
  // /api/datasources/.../health is legacy-only; on a multi-tenant stack the probe query (which has its own
  // deadline) decides on its own. The gate goes once this uses DataSourceWithBackend.callHealthCheck().
  if (getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaMultiTenantHomepage, false)) {
    return Promise.resolve(true);
  }
  let cache = healthCache.get(uid);
  if (!cache) {
    cache = createTtlCachedPromise(
      () =>
        withDeadline(HEALTH_CHECK_TIMEOUT_MS, undefined, (signal) =>
          getBackendSrv().get<{ status?: string }>(
            `/api/datasources/uid/${encodeURIComponent(uid)}/health`,
            undefined,
            undefined,
            { showErrorAlert: false, abortSignal: signal }
          )
        )
          .then((res) => res?.status === 'OK')
          .catch(() => false),
      PROBE_TTL_MS
    );
    healthCache.set(uid, cache);
  }
  return cache.get();
}

export function resetProbeHealth(): void {
  healthCache.clear();
}

/**
 * First candidate (priority order) whose probe confirms data, or null. Scans at most
 * MAX_PROBED_DATASOURCES candidates in batches of PROBE_BATCH_SIZE; each is probed once its own
 * /health is OK, and a hit returns as soon as every higher-priority candidate in its batch has
 * settled without one. Unhealthy candidates and probe errors read as no data. Each batch's
 * requests are cancelled when the batch ends (lower-priority siblings after a hit, stragglers
 * after a miss). A batch does not abort shared health checks; each health check owns its
 * 3-second cutoff.
 */
export async function findDatasourceWithData(
  candidates: DataSourceInstanceListItem[],
  hasData: (ds: DataSourceInstanceListItem, signal: AbortSignal) => Promise<boolean>
): Promise<DataSourceInstanceListItem | null> {
  const capped = candidates.slice(0, MAX_PROBED_DATASOURCES);
  for (let i = 0; i < capped.length; i += PROBE_BATCH_SIZE) {
    const batch = capped.slice(i, i + PROBE_BATCH_SIZE);
    const abort = new AbortController();
    try {
      const probes = batch.map((ds) =>
        isDatasourceHealthy(ds.uid)
          .then((ok) => ok && !abort.signal.aborted && hasData(ds, abort.signal))
          .catch(() => false)
      );
      // Awaited in priority order: a hit returns without waiting for lower-priority siblings.
      for (let j = 0; j < probes.length; j++) {
        if (await probes[j]) {
          return batch[j];
        }
      }
    } finally {
      // The batch is over either way: cancel whatever is still in flight — lower-priority siblings
      // after a hit, stragglers after a miss.
      abort.abort();
    }
  }
  return null;
}
