import { lastValueFrom, timeout, TimeoutError } from 'rxjs';

import { getFetchErrorContext } from '../../utils/getCachedPromise';
import { getBackendSrv } from '../backendSrv';

import { logAPIDiscoveryError } from './logging';

/** A discovery request that takes longer counts as unknown, so callers are never held up for long. */
export const API_DISCOVERY_TIMEOUT_MS = 5_000;

/**
 * Rejects the cached request after the failure is logged with its URL and reason. The rejection keeps
 * the unknown answer out of the cache, and `isHandled` stops `getCachedPromise` from logging it again.
 */
class DiscoveryRequestError extends Error {
  readonly isHandled = true;

  constructor(url: string, cause: unknown) {
    super(`API discovery: request to ${url} failed`, { cause });
    this.name = 'DiscoveryRequestError';
  }
}

export async function getWithTimeout(url: string): Promise<unknown> {
  // On the deadline, `timeout` errors and unsubscribes, which cancels the request.
  const { data } = await lastValueFrom(
    getBackendSrv()
      .fetch<unknown>({ url, method: 'GET', showErrorAlert: false, validatePath: true })
      .pipe(timeout(API_DISCOVERY_TIMEOUT_MS))
  );
  return data;
}

export function logRequestFailure(url: string, error: unknown): DiscoveryRequestError {
  const timedOut = error instanceof TimeoutError;
  logAPIDiscoveryError('API discovery: request failed', error, {
    ...getFetchErrorContext(error),
    url,
    reason: timedOut ? 'timeout' : 'error',
  });
  return new DiscoveryRequestError(url, error);
}
