import { NEVER, Observable, of, throwError } from 'rxjs';

import { type CurrentUserDTO, isObject, OrgRole } from '@grafana/data';
import { mockLogger } from '@grafana/test-utils/unstable';

import { config } from '../../config';
import { type MonitoringLogger } from '../../utils/logging';
import { type BackendSrv, type BackendSrvRequest, type FetchError, setBackendSrv } from '../backendSrv';
import { NoUserSessionError } from '../user';

import { API_DISCOVERY_TIMEOUT_MS, getDiscoveryDocument } from './request';

const URL = '/apis/example';
const backendFetch = jest.fn<Observable<{ data: unknown }>, [BackendSrvRequest]>();
let logger: MonitoringLogger;
const originalUser = config.bootData.user;

const isDocument = (value: unknown): value is { items: unknown[] } => isObject(value) && 'items' in value;

function fetchError(status: number): FetchError {
  return { status, statusText: `status ${status}`, data: {}, config: { url: URL } };
}

function setBootUser(user: Partial<CurrentUserDTO> | undefined) {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  config.bootData.user = user as CurrentUserDTO;
}

beforeEach(() => {
  jest.clearAllMocks();
  setBackendSrv({ fetch: backendFetch } as unknown as BackendSrv);
  logger = mockLogger('grafana/runtime.apis.discovery');
  setBootUser({ isSignedIn: true, orgRole: OrgRole.Viewer });
});

afterEach(() => {
  jest.useRealTimers();
});

afterAll(() => {
  config.bootData.user = originalUser;
});

describe('getDiscoveryDocument', () => {
  it('returns a response of the expected shape, requested without an error toast and with a validated path', async () => {
    backendFetch.mockReturnValue(of({ data: { items: [] } }));

    await expect(getDiscoveryDocument(URL, isDocument)).resolves.toEqual({ items: [] });
    expect(backendFetch).toHaveBeenCalledWith(
      expect.objectContaining({ url: URL, method: 'GET', showErrorAlert: false, validatePath: true })
    );
  });

  it('sends the given headers', async () => {
    backendFetch.mockReturnValue(of({ data: { items: [] } }));

    await getDiscoveryDocument(URL, isDocument, { headers: { Accept: 'application/json' } });

    expect(backendFetch).toHaveBeenCalledWith(expect.objectContaining({ headers: { Accept: 'application/json' } }));
  });

  it('rejects a 404 when not given notFound', async () => {
    backendFetch.mockReturnValue(throwError(() => fetchError(404)));

    await expect(getDiscoveryDocument(URL, isDocument, { headers: {} })).rejects.toMatchObject({ isHandled: true });
  });

  it.each([
    ['a server error', 500],
    ['a 401', 401],
    ['a 403', 403],
  ])('rejects on %s and logs it once, only to the discovery logger', async (_, status) => {
    const cacheLogger = mockLogger('grafana/runtime.utils.getCachedPromise');
    backendFetch.mockReturnValue(throwError(() => fetchError(status)));

    await expect(getDiscoveryDocument(URL, isDocument)).rejects.toMatchObject({ isHandled: true });
    expect(logger.logError).toHaveBeenCalledTimes(1);
    expect(logger.logError).toHaveBeenCalledWith(
      expect.any(Error),
      expect.objectContaining({ url: URL, status: String(status), reason: 'error' })
    );
    expect(cacheLogger.logError).not.toHaveBeenCalled();
  });

  it('rejects a response of another shape and logs it', async () => {
    backendFetch.mockReturnValue(of({ data: { kind: 'Status' } }));

    await expect(getDiscoveryDocument(URL, isDocument)).rejects.toMatchObject({ isHandled: true });
    expect(logger.logError).toHaveBeenCalledTimes(1);
  });

  it('resolves a 404 to notFound without a log, when given', async () => {
    backendFetch.mockReturnValue(throwError(() => fetchError(404)));

    await expect(getDiscoveryDocument(URL, isDocument, { notFound: undefined })).resolves.toBeUndefined();
    expect(logger.logError).not.toHaveBeenCalled();
  });

  it('rejects a request that outlasts the timeout, cancels it and logs the timeout', async () => {
    jest.useFakeTimers();
    const cancel = jest.fn();
    backendFetch.mockReturnValue(new Observable(() => cancel));

    const pending = expect(getDiscoveryDocument(URL, isDocument)).rejects.toMatchObject({ isHandled: true });
    await jest.advanceTimersByTimeAsync(API_DISCOVERY_TIMEOUT_MS);

    await pending;
    expect(cancel).toHaveBeenCalledTimes(1);
    expect(logger.logError).toHaveBeenCalledWith(expect.any(Error), expect.objectContaining({ reason: 'timeout' }));
  });

  it('rejects without a request or a log when there is no user session', async () => {
    setBootUser(undefined);
    backendFetch.mockReturnValue(NEVER);

    await expect(getDiscoveryDocument(URL, isDocument)).rejects.toBeInstanceOf(NoUserSessionError);
    expect(backendFetch).not.toHaveBeenCalled();
    expect(logger.logError).not.toHaveBeenCalled();
  });
});
