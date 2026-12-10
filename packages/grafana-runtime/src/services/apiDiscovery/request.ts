import { lastValueFrom, timeout, TimeoutError } from 'rxjs';

import { getFetchErrorContext } from '../../utils/getCachedPromise';
import { getBackendSrv, isFetchError } from '../backendSrv';
import { isSignedInOrAnonymous, NoUserSessionError } from '../user';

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

interface RequestOptions {
  headers?: Record<string, string>;
}

interface NotFoundOptions<N> extends RequestOptions {
  notFound: N;
}

/**
 * GETs a discovery document and returns it once `isValid` accepts its shape. Rejects without a user
 * session, and after it logs the failure when the request fails, times out or returns another shape.
 * With `notFound`, a 404 resolves to that value instead.
 */
export async function getDiscoveryDocument<T, N = never>(
  url: string,
  isValid: (value: unknown) => value is T,
  options: RequestOptions | NotFoundOptions<N> = {}
): Promise<T | N> {
  if (!isSignedInOrAnonymous()) {
    throw new NoUserSessionError();
  }

  try {
    const response = await getWithTimeout(url, options.headers);
    if (!isValid(response)) {
      throw new Error(`API discovery: unexpected response from ${url}`);
    }
    return response;
  } catch (error) {
    if ('notFound' in options && isFetchError(error) && error.status === 404) {
      return options.notFound;
    }
    throw logRequestFailure(url, error);
  }
}

async function getWithTimeout(url: string, headers?: Record<string, string>): Promise<unknown> {
  // On the deadline, `timeout` errors and unsubscribes, which cancels the request.
  const { data } = await lastValueFrom(
    getBackendSrv()
      .fetch<unknown>({ url, method: 'GET', headers, showErrorAlert: false, validatePath: true })
      .pipe(timeout(API_DISCOVERY_TIMEOUT_MS))
  );
  return data;
}

function logRequestFailure(url: string, error: unknown): DiscoveryRequestError {
  const timedOut = error instanceof TimeoutError;
  logAPIDiscoveryError('API discovery: request failed', error, {
    ...getFetchErrorContext(error),
    url,
    reason: timedOut ? 'timeout' : 'error',
  });
  return new DiscoveryRequestError(url, error);
}
