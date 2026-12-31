import FingerprintJS from '@fingerprintjs/fingerprintjs';
import { NEVER, Observable, Subject, of, lastValueFrom, throwError } from 'rxjs';
import { fromFetch } from 'rxjs/fetch';
import { delay, toArray } from 'rxjs/operators';

import { AppEvents, DataQueryErrorType, type EventBusExtended, PathValidationError } from '@grafana/data';
import { type BackendSrvRequest, config, type FetchError, type FetchResponse } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { TokenRevokedModal } from '../../features/users/TokenRevokedModal';
import { ShowModalReactEvent } from '../../types/events';
import { BackendSrv, type BackendSrvDependencies } from '../services/backend_srv';
import { type ContextSrv, type User } from '../services/context_srv';

const getTestContext = (overides?: object, mockFromFetch = true) => {
  const defaults = {
    data: { test: 'hello world' },
    ok: true,
    status: 200,
    statusText: 'Ok',
    isSignedIn: true,
    orgId: 1337,
    authenticatedBy: undefined as string | undefined,
    redirected: false,
    type: 'basic',
    url: 'http://localhost:3000/api/some-mock',
    headers: new Map(),
  };
  const props = { ...defaults, ...overides };
  const textMock = jest.fn().mockResolvedValue(JSON.stringify(props.data));
  const fromFetchMock = jest.fn().mockImplementation(() => {
    const mockedResponse = {
      ok: props.ok,
      status: props.status,
      statusText: props.statusText,
      headers: props.headers,
      text: textMock,
      redirected: false,
      type: 'basic',
      url: 'http://localhost:3000/api/some-mock',
    };
    return of(mockedResponse);
  });

  const appEventsMock: EventBusExtended = {
    emit: jest.fn(),
    publish: jest.fn(),
  } as jest.MockedObject<EventBusExtended>;

  const user: User = {
    isSignedIn: props.isSignedIn,
    orgId: props.orgId,
    authenticatedBy: props.authenticatedBy,
  } as jest.MockedObject<User>;
  const contextSrvMock: ContextSrv = {
    user,
  } as jest.MockedObject<ContextSrv>;
  const logoutMock = jest.fn();
  const parseRequestOptionsMock = jest.fn().mockImplementation((options) => options);

  const backendSrv = new BackendSrv({
    fromFetch: mockFromFetch ? fromFetchMock : fromFetch,
    appEvents: appEventsMock,
    contextSrv: contextSrvMock,
    logout: logoutMock,
  });

  backendSrv['parseRequestOptions'] = parseRequestOptionsMock;

  const expectCallChain = (calls = 1) => {
    expect(fromFetchMock).toHaveBeenCalledTimes(calls);
  };

  const expectRequestCallChain = (options: unknown, calls = 1) => {
    expect(parseRequestOptionsMock).toHaveBeenCalledTimes(1);
    expect(parseRequestOptionsMock).toHaveBeenCalledWith(options);
    expectCallChain(calls);
  };

  return {
    backendSrv,
    fromFetchMock,
    appEventsMock,
    contextSrvMock,
    textMock,
    logoutMock,
    parseRequestOptionsMock,
    expectRequestCallChain,
  };
};

const createUnauthorizedResponse = () =>
  ({
    ok: false,
    status: 401,
    statusText: 'Unauthorized',
    headers: new Map(),
    text: jest.fn().mockResolvedValue(JSON.stringify({ message: 'Unauthorized' })),
    redirected: false,
    type: 'basic',
    url: 'http://localhost:3000/api/some-mock',
  }) as unknown as Response;

jest.mock('app/core/utils/auth', () => ({
  ...jest.requireActual('app/core/utils/auth'),
  getSessionExpiry: () => 1,
  // pretend the session expiry cookie is always present so only the auth method decides
  hasRotatableSession: (authenticatedBy?: string) =>
    jest.requireActual('app/core/utils/auth').canRotateSessionToken(authenticatedBy),
}));

describe('backendSrv', () => {
  describe('parseRequestOptions', () => {
    it.each`
      retry        | url                                      | headers                           | orgId        | noBackendCache | expected
      ${undefined} | ${'http://localhost:3000/api/dashboard'} | ${undefined}                      | ${undefined} | ${undefined}   | ${{ hideFromInspector: false, retry: 0, url: 'http://localhost:3000/api/dashboard' }}
      ${1}         | ${'http://localhost:3000/api/dashboard'} | ${{ Authorization: 'Some Auth' }} | ${1}         | ${true}        | ${{ hideFromInspector: false, retry: 1, url: 'http://localhost:3000/api/dashboard', headers: { Authorization: 'Some Auth' } }}
      ${undefined} | ${'api/dashboard'}                       | ${undefined}                      | ${undefined} | ${undefined}   | ${{ hideFromInspector: true, retry: 0, url: 'api/dashboard' }}
      ${undefined} | ${'/api/dashboard'}                      | ${undefined}                      | ${undefined} | ${undefined}   | ${{ hideFromInspector: true, retry: 0, url: 'api/dashboard' }}
      ${undefined} | ${'/api/dashboard/'}                     | ${undefined}                      | ${undefined} | ${undefined}   | ${{ hideFromInspector: true, retry: 0, url: 'api/dashboard/' }}
      ${undefined} | ${'/api/dashboard/'}                     | ${{ Authorization: 'Some Auth' }} | ${undefined} | ${undefined}   | ${{ hideFromInspector: true, retry: 0, url: 'api/dashboard/', headers: { 'X-DS-Authorization': 'Some Auth' } }}
      ${undefined} | ${'/api/dashboard/'}                     | ${{ Authorization: 'Some Auth' }} | ${1}         | ${undefined}   | ${{ hideFromInspector: true, retry: 0, url: 'api/dashboard/', headers: { 'X-DS-Authorization': 'Some Auth', 'X-Grafana-Org-Id': 1 } }}
      ${undefined} | ${'/api/dashboard/'}                     | ${{ Authorization: 'Some Auth' }} | ${1}         | ${true}        | ${{ hideFromInspector: true, retry: 0, url: 'api/dashboard/', headers: { 'X-DS-Authorization': 'Some Auth', 'X-Grafana-Org-Id': 1, 'X-Grafana-NoCache': 'true' } }}
      ${1}         | ${'/api/dashboard/'}                     | ${undefined}                      | ${undefined} | ${undefined}   | ${{ hideFromInspector: true, retry: 1, url: 'api/dashboard/' }}
      ${1}         | ${'/api/dashboard/'}                     | ${{ Authorization: 'Some Auth' }} | ${undefined} | ${undefined}   | ${{ hideFromInspector: true, retry: 1, url: 'api/dashboard/', headers: { 'X-DS-Authorization': 'Some Auth' } }}
      ${1}         | ${'/api/dashboard/'}                     | ${{ Authorization: 'Some Auth' }} | ${1}         | ${undefined}   | ${{ hideFromInspector: true, retry: 1, url: 'api/dashboard/', headers: { 'X-DS-Authorization': 'Some Auth', 'X-Grafana-Org-Id': 1 } }}
      ${1}         | ${'/api/dashboard/'}                     | ${{ Authorization: 'Some Auth' }} | ${1}         | ${true}        | ${{ hideFromInspector: true, retry: 1, url: 'api/dashboard/', headers: { 'X-DS-Authorization': 'Some Auth', 'X-Grafana-Org-Id': 1, 'X-Grafana-NoCache': 'true' } }}
      ${undefined} | ${'api/datasources/proxy'}               | ${undefined}                      | ${undefined} | ${undefined}   | ${{ hideFromInspector: false, retry: 0, url: 'api/datasources/proxy' }}
    `(
      "when called with retry: '$retry', url: '$url' and orgId: '$orgId' then result should be '$expected'",
      async ({ retry, url, headers, orgId, noBackendCache, expected }) => {
        const srv = new BackendSrv({
          contextSrv: {
            user: {
              orgId: orgId,
            },
          },
        } as BackendSrvDependencies);

        if (noBackendCache) {
          await srv.withNoBackendCache(async () => {
            expect(srv['parseRequestOptions']({ retry, url, headers })).toEqual(expected);
          });
        } else {
          expect(srv['parseRequestOptions']({ retry, url, headers })).toEqual(expected);
        }
      }
    );
  });

  describe('device id', () => {
    afterEach(() => {
      config.anonymousEnabled = false;
      jest.restoreAllMocks();
    });

    it('does not load the fingerprint when anonymous access is disabled', () => {
      const loadSpy = jest.spyOn(FingerprintJS, 'load');
      config.anonymousEnabled = false;
      getTestContext();
      expect(loadSpy).not.toHaveBeenCalled();
    });

    it('loads the fingerprint when anonymous access is enabled', () => {
      const loadSpy = jest.spyOn(FingerprintJS, 'load').mockRejectedValue(new Error('not available'));
      jest.spyOn(console, 'error').mockImplementation(() => {});
      config.anonymousEnabled = true;
      getTestContext();
      expect(loadSpy).toHaveBeenCalledTimes(1);
    });
  });

  describe('chunked', () => {
    const bodyOf = (...parts: Array<Uint8Array | undefined>) => {
      const reads = [...parts.map((value) => ({ value, done: false })), { value: undefined, done: true }];
      return { getReader: () => ({ read: jest.fn(async () => reads.shift()!), cancel: jest.fn() }) };
    };

    const createSrv = (fromFetchResult: unknown) => {
      const fromFetchMock = jest.fn().mockReturnValue(fromFetchResult);
      const srv = new BackendSrv({
        fromFetch: fromFetchMock,
        contextSrv: { user: { orgId: 1337 } },
      } as unknown as BackendSrvDependencies);
      return { srv, fromFetchMock };
    };

    const streamResponse = (overrides: object = {}) => ({
      ok: true,
      status: 200,
      statusText: 'OK',
      headers: new Headers(),
      redirected: false,
      type: 'basic',
      url: '/query',
      body: bodyOf(new Uint8Array([1, 2]), new Uint8Array([3])),
      ...overrides,
    });

    it('sends a POST with the body, the request headers and the same defaults as fetch()', async () => {
      const { srv, fromFetchMock } = createSrv(of(streamResponse()));
      const options = {
        url: '/apis/query.grafana.app/v0alpha1/namespaces/default/query',
        method: 'POST',
        data: { queries: [{ refId: 'A' }] },
        headers: { Accept: 'text/jsonl', Authorization: 'Bearer token' },
      };

      await lastValueFrom(srv.chunked(options).pipe(toArray()));

      const [url, init] = fromFetchMock.mock.calls[0];
      expect(url).toBe('apis/query.grafana.app/v0alpha1/namespaces/default/query');
      expect(init.method).toBe('POST');
      expect(init.body).toBe('{"queries":[{"refId":"A"}]}');
      expect(init.headers.get('accept')).toBe('text/jsonl');
      expect(init.headers.get('content-type')).toBe('application/json');
      expect(init.headers.get('x-grafana-org-id')).toBe('1337');
      expect(init.headers.get('x-ds-authorization')).toBe('Bearer token');
      expect(init.headers.get('authorization')).toBeNull();
    });

    it('sends the URL-login JWT header like fetch()', async () => {
      const { config } = jest.requireActual('@grafana/runtime');
      const prev = { jwtUrlLogin: config.jwtUrlLogin, jwtHeaderName: config.jwtHeaderName };
      config.jwtUrlLogin = true;
      config.jwtHeaderName = 'X-JWT-Assertion';
      window.history.pushState({}, '', '/?auth_token=abc123');
      try {
        const { srv, fromFetchMock } = createSrv(of(streamResponse()));
        const options = { url: '/apis/query', headers: { Accept: 'text/jsonl' } };
        await lastValueFrom(srv.chunked(options).pipe(toArray()));

        expect(fromFetchMock.mock.calls[0][1].headers.get('x-jwt-assertion')).toBe('abc123');
        expect(options.headers).toEqual({ Accept: 'text/jsonl' });
      } finally {
        Object.assign(config, prev);
        window.history.pushState({}, '', '/');
      }
    });

    it('does not change the options of the caller', async () => {
      const { srv } = createSrv(of(streamResponse()));
      const options = { url: '/apis/query', method: 'POST', headers: { Authorization: 'Bearer token' } };

      await lastValueFrom(srv.chunked(options).pipe(toArray()));

      expect(options).toEqual({ url: '/apis/query', method: 'POST', headers: { Authorization: 'Bearer token' } });
    });

    it('emits every chunk of the body and then an empty chunk that marks the end', async () => {
      const { srv } = createSrv(of(streamResponse()));

      const responses = await lastValueFrom(srv.chunked({ url: '/apis/query' }).pipe(toArray()));

      expect(responses.map((r) => r.data)).toEqual([new Uint8Array([1, 2]), new Uint8Array([3]), undefined]);
    });

    it('emits a response that is not ok with its status instead of throwing', async () => {
      const { srv } = createSrv(
        of(streamResponse({ ok: false, status: 502, statusText: 'Bad Gateway', body: bodyOf(new Uint8Array([123])) }))
      );

      const responses = await lastValueFrom(srv.chunked({ url: '/apis/query' }).pipe(toArray()));

      expect(responses[0]).toMatchObject({ ok: false, status: 502, statusText: 'Bad Gateway' });
    });

    it('aborts the request when the subscriber unsubscribes', () => {
      const { srv, fromFetchMock } = createSrv(NEVER);

      const subscription = srv.chunked({ url: '/apis/query' }).subscribe();
      const signal: AbortSignal = fromFetchMock.mock.calls[0][1].signal;
      expect(signal.aborted).toBe(false);

      subscription.unsubscribe();

      expect(signal.aborted).toBe(true);
    });
  });

  describe('request', () => {
    const testMessage = 'Datasource updated';
    const errorMessage = 'UnAuthorized';

    describe('when making a successful call and conditions for showSuccessAlert are not favorable', () => {
      it('then it should return correct result and not emit anything', async () => {
        const { backendSrv, appEventsMock, expectRequestCallChain } = getTestContext({
          data: { message: testMessage },
        });
        const url = '/api/dashboard/';
        const result = await backendSrv.request({ url, method: 'DELETE', showSuccessAlert: false });

        expect(result).toEqual({ message: testMessage });
        expect(appEventsMock.emit).not.toHaveBeenCalled();
        expectRequestCallChain({ url, method: 'DELETE', showSuccessAlert: false });
      });
    });

    describe('when making a successful call and conditions for showSuccessAlert are favorable', () => {
      it('then it should emit correct message', async () => {
        const { backendSrv, appEventsMock, expectRequestCallChain } = getTestContext({
          data: { message: testMessage },
        });
        const url = '/api/dashboard/';
        const result = await backendSrv.request({ url, method: 'DELETE', showSuccessAlert: true });

        expect(result).toEqual({ message: testMessage });
        expect(appEventsMock.emit).toHaveBeenCalledTimes(1);
        expect(appEventsMock.emit).toHaveBeenCalledWith(AppEvents.alertSuccess, [testMessage]);
        expectRequestCallChain({ url, method: 'DELETE', showSuccessAlert: true });
      });
    });

    describe('when making an unsuccessful call and conditions for retry are favorable and rotateToken does not throw', () => {
      const url = '/api/dashboard/';
      const okResponse = { ok: true, status: 200, statusText: 'OK', data: { message: 'Ok' } };

      let fetchMock: jest.SpyInstance;
      afterEach(() => {
        fetchMock.mockClear();
      });
      afterAll(() => {
        fetchMock.mockRestore();
      });

      it('then it should retry', async () => {
        fetchMock = jest
          .spyOn(global, 'fetch')
          .mockRejectedValueOnce({
            ok: false,
            status: 401,
            statusText: errorMessage,
            headers: new Map(),
            text: jest.fn().mockResolvedValue(JSON.stringify({ test: 'hello world' })),
            data: { message: errorMessage },
            url,
          })
          .mockResolvedValueOnce({
            ok: true,
            status: 200,
            headers: new Map(),
            text: jest.fn().mockResolvedValue(JSON.stringify({ test: 'hello world' })),
            data: { message: 'OK' },
            url,
          } as unknown as Response);

        const { backendSrv, appEventsMock, logoutMock } = getTestContext(
          {
            ok: false,
            status: 401,
            statusText: errorMessage,
            data: { message: errorMessage },
            url,
          },
          false
        );

        backendSrv.rotateToken = jest.fn().mockResolvedValue(okResponse);

        await backendSrv.request({ url, method: 'GET', retry: 0 }).finally(() => {
          expect(appEventsMock.emit).not.toHaveBeenCalled();
          expect(logoutMock).not.toHaveBeenCalled();
          expect(backendSrv.rotateToken).toHaveBeenCalledTimes(1);
          expect(fetchMock).toHaveBeenCalledTimes(2); // expecting 2 calls because of retry and because the tokenRotation is mocked
        });
      });
    });

    describe('when making an unsuccessful call and the request was authenticated without a session', () => {
      it('then it should not rotate the token', async () => {
        const url = '/api/dashboard/';
        const { backendSrv, logoutMock } = getTestContext({
          ok: false,
          status: 401,
          statusText: errorMessage,
          data: { message: errorMessage },
          url,
          authenticatedBy: 'jwt',
        });

        backendSrv.rotateToken = jest.fn();
        backendSrv.loginPing = jest.fn().mockResolvedValue({ ok: true } as FetchResponse);

        await backendSrv.request({ url, method: 'GET', retry: 0 }).catch(() => {
          expect(backendSrv.rotateToken).not.toHaveBeenCalled();
          expect(backendSrv.loginPing).toHaveBeenCalledTimes(1);
          expect(logoutMock).not.toHaveBeenCalled();
        });
      });
    });

    it('rotates and retries when the server requires rotation despite a JWT auth label', async () => {
      const { backendSrv, fromFetchMock } = getTestContext({ authenticatedBy: 'jwt' });
      fromFetchMock.mockReturnValueOnce(
        of({
          ...createUnauthorizedResponse(),
          text: async () => JSON.stringify({ messageId: 'session.token.rotate' }),
        })
      );

      await expect(backendSrv.request({ url: '/api/ds/query', method: 'POST', retry: 0 })).resolves.toEqual({
        test: 'hello world',
      });
      expect(fromFetchMock.mock.calls.map(([url]) => url)).toEqual([
        '/api/ds/query',
        '/api/user/auth-tokens/rotate',
        '/api/ds/query',
      ]);
    });

    describe('when making an unsuccessful call because of soft token revocation', () => {
      it('then it should dispatch show Token Revoked modal event', async () => {
        const url = '/api/dashboard/';
        const { backendSrv, appEventsMock, logoutMock, expectRequestCallChain } = getTestContext({
          ok: false,
          status: 401,
          statusText: errorMessage,
          data: { message: 'Token revoked', error: { id: 'ERR_TOKEN_REVOKED', maxConcurrentSessions: 3 } },
          url,
        });

        backendSrv.rotateToken = jest.fn();

        await backendSrv.request({ url, method: 'GET', retry: 0 }).catch(() => {
          expect(appEventsMock.publish).toHaveBeenCalledTimes(1);
          expect(appEventsMock.publish).toHaveBeenCalledWith(
            new ShowModalReactEvent({
              component: TokenRevokedModal,
              props: {
                maxConcurrentSessions: 3,
              },
            })
          );
          expect(backendSrv.rotateToken).not.toHaveBeenCalled();
          expect(logoutMock).not.toHaveBeenCalled();
          expectRequestCallChain({ url, method: 'GET', retry: 0 });
        });
      });
    });

    describe('when making an unsuccessful call and conditions for retry are favorable and retry throws', () => {
      it('then it throw error', async () => {
        jest.useFakeTimers();
        const { backendSrv, appEventsMock, logoutMock, expectRequestCallChain } = getTestContext({
          ok: false,
          status: 401,
          statusText: errorMessage,
          data: { message: errorMessage },
        });

        backendSrv.rotateToken = jest
          .fn()
          .mockRejectedValue({ status: 403, statusText: 'Forbidden', data: { message: 'Forbidden' } });
        const url = '/api/dashboard/';

        await backendSrv
          .request({ url, method: 'GET', retry: 0 })
          .catch((error) => {
            expect(error.status).toBe(403);
            expect(error.statusText).toBe('Forbidden');
            expect(error.data).toEqual({ message: 'Forbidden' });
            expect(appEventsMock.emit).not.toHaveBeenCalled();
            expect(backendSrv.rotateToken).toHaveBeenCalledTimes(1);
            expect(logoutMock).not.toHaveBeenCalled();
            expectRequestCallChain({ url, method: 'GET', retry: 0 });
            jest.advanceTimersByTime(50);
          })
          .catch((error) => {
            expect(error).toEqual({ message: 'Forbidden' });
            expect(appEventsMock.emit).toHaveBeenCalledTimes(1);
            expect(appEventsMock.emit).toHaveBeenCalledWith(AppEvents.alertWarning, ['Forbidden', '']);
          });
      });
    });

    describe('when concurrent requests require a login check', () => {
      it('performs a single login ping', async () => {
        const { backendSrv, fromFetchMock } = getTestContext({ authenticatedBy: 'jwt' });
        const loginPingResponse = new Subject<Response>();
        const unauthorizedError = {
          status: 401,
          statusText: 'Unauthorized',
          data: { message: 'Unauthorized' },
        };

        fromFetchMock.mockImplementation((input) => {
          if (String(input).includes('/api/login/ping')) {
            return loginPingResponse;
          }
          return throwError(() => unauthorizedError);
        });

        const requests = Array.from({ length: 10 }, (_, index) =>
          backendSrv.request({ url: `/api/dashboards/${index}`, method: 'GET', retry: 0 })
        );

        loginPingResponse.error(unauthorizedError);
        await Promise.allSettled(requests);

        const loginPingRequests = fromFetchMock.mock.calls.filter(([input]) =>
          String(input).includes('/api/login/ping')
        );
        expect(loginPingRequests).toHaveLength(1);
      });

      it('does not check the session for a request that fails after logout', async () => {
        const { backendSrv, contextSrvMock, fromFetchMock, logoutMock } = getTestContext({ authenticatedBy: 'jwt' });
        const firstResponse = new Subject<Response>();
        const secondResponse = new Subject<Response>();
        const unauthorizedResponse = createUnauthorizedResponse();

        logoutMock.mockImplementation(() => {
          contextSrvMock.user.isSignedIn = false;
        });
        fromFetchMock.mockImplementation((input) => {
          const url = String(input);
          if (url.includes('/api/login/ping')) {
            return of(unauthorizedResponse);
          }
          return url.includes('/api/dashboards/first') ? firstResponse : secondResponse;
        });

        const firstRequest = backendSrv.request({ url: '/api/dashboards/first', method: 'GET', retry: 0 });
        const secondRequest = backendSrv.request({ url: '/api/dashboards/second', method: 'GET', retry: 0 });

        firstResponse.next(unauthorizedResponse);
        firstResponse.complete();
        await Promise.allSettled([firstRequest]);

        secondResponse.next(unauthorizedResponse);
        secondResponse.complete();
        await Promise.allSettled([secondRequest]);

        const loginPingRequests = fromFetchMock.mock.calls.filter(([input]) =>
          String(input).includes('/api/login/ping')
        );
        expect(loginPingRequests).toHaveLength(1);
      });
    });

    describe('when the login ping fails with a server error', () => {
      it('does not show an alert', async () => {
        jest.useFakeTimers();
        const { backendSrv, appEventsMock, fromFetchMock, logoutMock } = getTestContext({ authenticatedBy: 'jwt' });
        const serverErrorResponse = {
          ...createUnauthorizedResponse(),
          status: 500,
          statusText: 'Internal Server Error',
          text: jest.fn().mockResolvedValue(JSON.stringify({ message: 'Internal Server Error' })),
        } as unknown as Response;

        fromFetchMock.mockImplementation((input) =>
          of(String(input).includes('/api/login/ping') ? serverErrorResponse : createUnauthorizedResponse())
        );

        await expect(backendSrv.request({ url: '/api/dashboards/1', method: 'GET', retry: 0 })).rejects.toMatchObject({
          status: 500,
        });
        jest.advanceTimersByTime(50);

        expect(appEventsMock.emit).not.toHaveBeenCalled();
        expect(logoutMock).not.toHaveBeenCalled();
        jest.useRealTimers();
      });
    });

    describe('when showing error alert', () => {
      describe('when showErrorAlert is undefined and url is a normal api call', () => {
        it('It should emit alert event for normal api errors', async () => {
          const { backendSrv, appEventsMock } = getTestContext({});
          backendSrv.showErrorAlert(
            {
              url: 'api/do/something',
            } as BackendSrvRequest,
            {
              data: {
                message: 'Something failed',
                error: 'Error',
                traceID: 'bogus-trace-id',
              },
            } as FetchError
          );
          expect(appEventsMock.emit).toHaveBeenCalledWith(AppEvents.alertError, [
            'Something failed',
            '',
            'bogus-trace-id',
          ]);
        });

        it('It should favor error.message for fetch errors when error.data.message is Unexpected error', async () => {
          const { backendSrv, appEventsMock } = getTestContext({});
          backendSrv.showErrorAlert(
            {
              url: 'api/do/something',
            } as BackendSrvRequest,
            {
              data: {
                message: 'Unexpected error',
              },
              message: 'Failed to fetch',
              status: 500,
              config: {
                url: '',
              },
            } as FetchError
          );
          expect(appEventsMock.emit).toHaveBeenCalledWith(AppEvents.alertError, ['Failed to fetch', '']);
        });
      });
    });

    describe('when fallback is configured', () => {
      const loadingMessage = 'Your instance is loading, and will be ready shortly.';
      const showError = (backendSrv: BackendSrv, status: number, code?: string, message = loadingMessage) =>
        backendSrv.showErrorAlert(
          { url: 'api/do/something' } as BackendSrvRequest,
          {
            status,
            data: { code, message },
          } as FetchError
        );
      const enableMtFallback = () => setTestFlags({ [FlagKeys.GrafanaMtFallback]: { allowList: ['/dashboards'] } });

      afterEach(() => {
        setTestFlags({});
      });

      it.each(['Loading', 'Restoring'])('does not emit an alert for a 503 with the %s code', (code) => {
        enableMtFallback();
        const { backendSrv, appEventsMock } = getTestContext({});

        showError(backendSrv, 503, code);

        expect(appEventsMock.emit).not.toHaveBeenCalled();
      });

      it('does not emit an alert for the click on the checkbox response (Loading code)', () => {
        enableMtFallback();
        const { backendSrv, appEventsMock } = getTestContext({});

        showError(backendSrv, 503, 'Loading', 'Click on the checkbox to continue loading your instance');

        expect(appEventsMock.emit).not.toHaveBeenCalled();
      });

      it('still emits an alert for a 503 with a different code', () => {
        enableMtFallback();
        const { backendSrv, appEventsMock } = getTestContext({});

        showError(backendSrv, 503, 'Other', 'Service unavailable');

        expect(appEventsMock.emit).toHaveBeenCalledWith(AppEvents.alertError, ['Service unavailable', '', undefined]);
      });

      it('still emits an alert for a 503 with the loading message but no code', () => {
        enableMtFallback();
        const { backendSrv, appEventsMock } = getTestContext({});

        showError(backendSrv, 503);

        expect(appEventsMock.emit).toHaveBeenCalledWith(AppEvents.alertError, [loadingMessage, '', undefined]);
      });

      it.each(['Loading', 'Restoring'])('still emits an alert for a non-503 error with the %s code', (code) => {
        enableMtFallback();
        const { backendSrv, appEventsMock } = getTestContext({});

        showError(backendSrv, 500, code);

        expect(appEventsMock.emit).toHaveBeenCalledWith(AppEvents.alertError, [loadingMessage, '', undefined]);
      });

      it.each(['Loading', 'Restoring'])(
        'still emits an alert for a 503 with the %s code when MT fallback is not configured',
        (code) => {
          const { backendSrv, appEventsMock } = getTestContext({});

          showError(backendSrv, 503, code);

          expect(appEventsMock.emit).toHaveBeenCalledWith(AppEvents.alertError, [loadingMessage, '', undefined]);
        }
      );
    });

    describe('when error response body is HTML', () => {
      it('should replace HTML body with status-based message', async () => {
        jest.useFakeTimers();
        const htmlBody = '<!DOCTYPE html><html><body><h1>502 Bad Gateway</h1></body></html>';
        const { backendSrv, appEventsMock, expectRequestCallChain } = getTestContext({
          ok: false,
          status: 502,
          statusText: 'Bad Gateway',
          data: htmlBody,
        });
        const url = '/api/dashboard/';

        await backendSrv
          .request({ url, method: 'GET' })
          .catch((error) => {
            expect(error.data.message).toBe('502 Bad Gateway');
            expect(error.data.response).toBe(htmlBody);
            expectRequestCallChain({ url, method: 'GET' });
            jest.advanceTimersByTime(50);
          })
          .catch((error) => {
            expect(appEventsMock.emit).toHaveBeenCalledWith(AppEvents.alertError, ['502 Bad Gateway', '', undefined]);
          });
      });

      it('should replace HTML body starting with <html> tag', async () => {
        jest.useFakeTimers();
        const htmlBody = '<html><body>503 Service Unavailable</body></html>';
        const { backendSrv, expectRequestCallChain } = getTestContext({
          ok: false,
          status: 503,
          statusText: 'Service Unavailable',
          data: htmlBody,
        });
        const url = '/api/dashboard/';

        await backendSrv.request({ url, method: 'GET' }).catch((error) => {
          expect(error.data.message).toBe('503 Service Unavailable');
          expect(error.data.response).toBe(htmlBody);
          expectRequestCallChain({ url, method: 'GET' });
        });
      });

      it('should not replace non-HTML string error bodies', async () => {
        jest.useFakeTimers();
        const { backendSrv, expectRequestCallChain } = getTestContext({
          ok: false,
          status: 500,
          statusText: 'Internal Server Error',
          data: 'some plain text error',
        });
        const url = '/api/dashboard/';

        await backendSrv.request({ url, method: 'GET' }).catch((error) => {
          expect(error.data.message).toBe('some plain text error');
          expectRequestCallChain({ url, method: 'GET' });
        });
      });
    });

    describe('when making an unsuccessful 422 call', () => {
      it('then it should emit Validation failed message', async () => {
        jest.useFakeTimers();
        const { backendSrv, appEventsMock, logoutMock, expectRequestCallChain } = getTestContext({
          ok: false,
          status: 422,
          statusText: 'Unprocessable Entity',
          data: { message: 'Unprocessable Entity' },
        });
        const url = '/api/dashboard/';

        await backendSrv
          .request({ url, method: 'GET' })
          .catch((error) => {
            expect(error.status).toBe(422);
            expect(error.statusText).toBe('Unprocessable Entity');
            expect(error.data).toEqual({ message: 'Unprocessable Entity' });
            expect(appEventsMock.emit).not.toHaveBeenCalled();
            expect(logoutMock).not.toHaveBeenCalled();
            expectRequestCallChain({ url, method: 'GET' });
            jest.advanceTimersByTime(50);
          })
          .catch((error) => {
            expect(error).toEqual({ message: 'Unprocessable Entity' });
            expect(appEventsMock.emit).toHaveBeenCalledTimes(1);
            expect(appEventsMock.emit).toHaveBeenCalledWith(AppEvents.alertWarning, [
              'Validation failed',
              'Unprocessable Entity',
            ]);
          });
      });
    });

    describe('when making an unsuccessful call and we handle the error', () => {
      it('then it should not emit message', async () => {
        jest.useFakeTimers();
        const { backendSrv, appEventsMock, logoutMock, expectRequestCallChain } = getTestContext({
          ok: false,
          status: 404,
          statusText: 'Not found',
          data: { message: 'Not found' },
        });
        const url = '/api/dashboard/';

        await backendSrv.request({ url, method: 'GET' }).catch((error) => {
          expect(error.status).toBe(404);
          expect(error.statusText).toBe('Not found');
          expect(error.data).toEqual({ message: 'Not found' });
          expect(appEventsMock.emit).not.toHaveBeenCalled();
          expect(logoutMock).not.toHaveBeenCalled();
          expectRequestCallChain({ url, method: 'GET' });
          error.isHandled = true;
          jest.advanceTimersByTime(50);
          expect(appEventsMock.emit).not.toHaveBeenCalled();
        });
      });
    });

    describe('traceId handling', () => {
      const opts = { url: '/something', method: 'GET' };
      it('should handle a success-response without traceId', async () => {
        const ctx = getTestContext({ status: 200, statusText: 'OK', headers: new Headers() });
        const res = await lastValueFrom(ctx.backendSrv.fetch(opts));
        expect(res.traceId).toBeUndefined();
      });

      it('should handle a success-response with traceId', async () => {
        const ctx = getTestContext({
          status: 200,
          statusText: 'OK',
          headers: new Headers({
            'grafana-trace-id': 'traceId1',
          }),
        });
        const res = await lastValueFrom(ctx.backendSrv.fetch(opts));
        expect(res.traceId).toBe('traceId1');
      });

      it('should handle an error-response without traceId', () => {
        const ctx = getTestContext({
          ok: false,
          status: 500,
          statusText: 'INTERNAL SERVER ERROR',
          headers: new Headers(),
        });
        return lastValueFrom(ctx.backendSrv.fetch(opts)).then(
          (data) => {
            throw new Error('must not get here');
          },
          (error) => {
            expect(error.traceId).toBeUndefined();
          }
        );
      });

      it('should handle an error-response with traceId', () => {
        const ctx = getTestContext({
          ok: false,
          status: 500,
          statusText: 'INTERNAL SERVER ERROR',
          headers: new Headers({
            'grafana-trace-id': 'traceId1',
          }),
        });
        return lastValueFrom(ctx.backendSrv.fetch(opts)).then(
          (data) => {
            throw new Error('must not get here');
          },
          (error) => {
            expect(error.traceId).toBe('traceId1');
          }
        );
      });
    });
  });

  describe('datasourceRequest', () => {
    describe('when called with the same requestId twice', () => {
      it('then it should cancel the first call and the first call should be unsubscribed', async () => {
        const url = '/api/dashboard/';
        const { backendSrv, fromFetchMock } = getTestContext({ url });
        const unsubscribe = jest.fn();
        const slowData = { message: 'Slow Request' };
        const slowFetch = new Observable((subscriber) => {
          subscriber.next({
            ok: true,
            status: 200,
            statusText: 'Ok',
            headers: new Map(),
            text: () => Promise.resolve(JSON.stringify(slowData)),
            redirected: false,
            type: 'basic',
            url,
          });
          return unsubscribe;
        }).pipe(delay(10000));

        const fastData = { message: 'Fast Request' };
        const fastFetch = of({
          ok: true,
          status: 200,
          statusText: 'Ok',
          headers: new Map(),
          text: () => Promise.resolve(JSON.stringify(fastData)),
          redirected: false,
          type: 'basic',
          url,
        });

        fromFetchMock.mockImplementationOnce(() => slowFetch);
        fromFetchMock.mockImplementation(() => fastFetch);

        const options = {
          url,
          method: 'GET',
          requestId: 'A',
        };

        let slowError = null;
        backendSrv.request(options).catch((err) => {
          slowError = err;
        });

        const fastResponse = await backendSrv.request(options);

        expect(fastResponse).toEqual({
          message: 'Fast Request',
        });

        expect(unsubscribe).toHaveBeenCalledTimes(1);

        expect(slowError).toEqual({
          type: DataQueryErrorType.Cancelled,
          cancelled: true,
          data: null,
          status: -1,
          statusText: 'Request was aborted',
          config: options,
        });
      });
    });

    describe('when making an unsuccessful call and conditions for retry are favorable and rotateToken does not throw', () => {
      const url = '/api/dashboard/';
      const okResponse = { ok: true, status: 200, statusText: 'OK', data: { message: 'Ok' } };

      let fetchMock: jest.SpyInstance;
      afterEach(() => {
        fetchMock.mockClear();
      });
      afterAll(() => {
        fetchMock.mockRestore();
      });

      it('then it should retry', async () => {
        fetchMock = jest
          .spyOn(global, 'fetch')
          .mockRejectedValueOnce({
            ok: false,
            status: 401,
            statusText: 'UnAuthorized',
            headers: new Map(),
            text: jest.fn().mockResolvedValue(JSON.stringify({ test: 'hello world' })),
            data: { message: 'UnAuthorized' },
            url,
          })
          .mockResolvedValueOnce({
            ok: true,
            status: 200,
            headers: new Map(),
            text: jest.fn().mockResolvedValue(JSON.stringify({ test: 'hello world' })),
            data: { message: 'OK' },
            url,
          } as unknown as Response);

        const { backendSrv, logoutMock } = getTestContext(
          {
            ok: false,
            status: 401,
            statusText: 'UnAuthorized',
            data: { message: 'UnAuthorized' },
          },
          false
        );

        backendSrv.rotateToken = jest.fn().mockResolvedValue(okResponse);

        await backendSrv.datasourceRequest({ url, method: 'GET', retry: 0 }).finally(() => {
          expect(logoutMock).not.toHaveBeenCalled();
          expect(backendSrv.rotateToken).toHaveBeenCalledTimes(1);
          expect(fetchMock).toHaveBeenCalledTimes(2); // expecting 2 calls because of retry and because the tokenRotation is mocked
        });
      });
    });

    describe('when making an unsuccessful call because of soft token revocation', () => {
      it('then it should dispatch show Token Revoked modal event', async () => {
        const { backendSrv, logoutMock, appEventsMock, expectRequestCallChain } = getTestContext({
          ok: false,
          status: 401,
          statusText: 'UnAuthorized',
          data: { message: 'Token revoked', error: { id: 'ERR_TOKEN_REVOKED', maxConcurrentSessions: 3 } },
        });

        backendSrv.rotateToken = jest.fn();

        const url = '/api/dashboard/';

        await backendSrv.datasourceRequest({ url, method: 'GET', retry: 0 }).catch((error) => {
          expect(appEventsMock.publish).toHaveBeenCalledTimes(1);
          expect(appEventsMock.publish).toHaveBeenCalledWith(
            new ShowModalReactEvent({
              component: TokenRevokedModal,
              props: {
                maxConcurrentSessions: 3,
              },
            })
          );
          expect(backendSrv.rotateToken).not.toHaveBeenCalled();
          expect(logoutMock).not.toHaveBeenCalled();
          expectRequestCallChain({ url, method: 'GET', retry: 0 });
        });
      });
    });

    describe('when making an unsuccessful call and conditions for retry are favorable and retry throws', () => {
      it('then it throw error', async () => {
        const { backendSrv, logoutMock, expectRequestCallChain } = getTestContext({
          ok: false,
          status: 401,
          statusText: 'UnAuthorized',
          data: { message: 'UnAuthorized' },
        });

        const options = {
          url: '/api/dashboard/',
          method: 'GET',
          retry: 0,
        };

        backendSrv.rotateToken = jest
          .fn()
          .mockRejectedValue({ status: 403, statusText: 'Forbidden', data: { message: 'Forbidden' } });

        await backendSrv.datasourceRequest(options).catch((error) => {
          expect(error.status).toBe(403);
          expect(error.statusText).toBe('Forbidden');
          expect(error.data).toEqual({ message: 'Forbidden' });
          expect(backendSrv.rotateToken).toHaveBeenCalledTimes(1);
          expect(logoutMock).not.toHaveBeenCalled();
          expectRequestCallChain(options);
        });
      });
    });

    describe('when making an Internal Error call', () => {
      it('then it should throw cancelled error', async () => {
        const { backendSrv, logoutMock, expectRequestCallChain } = getTestContext({
          ok: false,
          status: 500,
          statusText: 'Internal Server Error',
          data: 'Internal Server Error',
        });

        const options = {
          url: '/api/dashboard/',
          method: 'GET',
        };

        await backendSrv.datasourceRequest(options).catch((error) => {
          expect(error).toEqual({
            status: 500,
            statusText: 'Internal Server Error',
            config: options,
            data: {
              error: 'Internal Server Error',
              response: 'Internal Server Error',
              message: 'Internal Server Error',
            },
          });
          expect(logoutMock).not.toHaveBeenCalled();
          expectRequestCallChain(options);
        });
      });
    });

    describe('when formatting prometheus error', () => {
      it('then it should throw cancelled error', async () => {
        const { backendSrv, logoutMock, expectRequestCallChain } = getTestContext({
          ok: false,
          status: 403,
          statusText: 'Forbidden',
          data: { error: 'Forbidden' },
        });
        const options = {
          url: '/api/dashboard/',
          method: 'GET',
        };

        let inspectorPacket: FetchResponse | FetchError;
        backendSrv.getInspectorStream().subscribe({
          next: (rsp) => (inspectorPacket = rsp.response),
        });

        await backendSrv.datasourceRequest(options).catch((error) => {
          expect(error).toEqual({
            status: 403,
            statusText: 'Forbidden',
            config: options,
            data: {
              error: 'Forbidden',
              message: 'Forbidden',
            },
          });
          expect(inspectorPacket).toEqual(error);
          expect(logoutMock).not.toHaveBeenCalled();
          expectRequestCallChain(options);
        });
      });
    });
  });

  describe('cancelAllInFlightRequests', () => {
    describe('when called with 2 separate requests and then cancelAllInFlightRequests is called', () => {
      const url = '/api/dashboard/';

      const getRequestObservable = (message: string, unsubscribe: jest.Mock) =>
        new Observable((subscriber) => {
          subscriber.next({
            ok: true,
            status: 200,
            statusText: 'Ok',
            text: () => Promise.resolve(JSON.stringify({ message })),
            headers: {
              map: {
                'content-type': 'application/json',
              },
            },
            redirected: false,
            type: 'basic',
            url,
          });
          return unsubscribe;
        }).pipe(delay(10000));

      it('then it both requests should be cancelled and unsubscribed', async () => {
        const unsubscribe = jest.fn();
        const { backendSrv, fromFetchMock } = getTestContext({ url });
        const firstObservable = getRequestObservable('First', unsubscribe);
        const secondObservable = getRequestObservable('Second', unsubscribe);

        fromFetchMock.mockImplementationOnce(() => firstObservable);
        fromFetchMock.mockImplementation(() => secondObservable);

        const options = {
          url,
          method: 'GET',
        };

        const firstRequest = backendSrv.request(options);
        const secondRequest = backendSrv.request(options);

        backendSrv.cancelAllInFlightRequests();

        let catchedError: any = null;

        try {
          await Promise.all([firstRequest, secondRequest]);
        } catch (err) {
          catchedError = err;
        }

        expect(catchedError.type).toEqual(DataQueryErrorType.Cancelled);
        expect(catchedError.statusText).toEqual('Request was aborted');
        expect(unsubscribe).toHaveBeenCalledTimes(2);
      });
    });
  });

  describe('validatePath functionality', () => {
    describe('when validatePath is enabled in options', () => {
      it.each(['get', 'post', 'put', 'patch', 'delete'] as const)(
        'should sanitize malicious paths in $method requests',
        async (method) => {
          const { backendSrv } = getTestContext();
          const maliciousUrl = '/api/users/%2e%2e/admin';

          const promise =
            method === 'get'
              ? backendSrv[method](maliciousUrl, undefined, undefined, { validatePath: true })
              : backendSrv[method](maliciousUrl, undefined, { validatePath: true });

          await expect(promise).rejects.toThrow(PathValidationError);
          await expect(promise).rejects.toThrow('Invalid request path');
        }
      );

      it('should preserve safe paths when sanitizing', async () => {
        const { backendSrv } = getTestContext();
        const safeUrl = '/api/users/123';

        const promise = backendSrv.get(safeUrl, undefined, undefined, { validatePath: true });

        await expect(promise).resolves.toBeDefined();
      });

      it('should sanitise paths when calling .request', async () => {
        const { backendSrv } = getTestContext();
        const maliciousUrl = '/api/users/%2e%2e/admin';

        const promise = backendSrv.request({ url: maliciousUrl, method: 'GET', validatePath: true });

        await expect(promise).rejects.toThrow(PathValidationError);
      });

      it('should sanitise paths when calling .fetch', async () => {
        const { backendSrv } = getTestContext();
        const maliciousUrl = '/api/users/%2e%2e/admin';

        await expect(backendSrv.fetch({ url: maliciousUrl, method: 'GET', validatePath: true })).toEmitValuesWith(
          (received) => {
            expect(received.length).toEqual(1);

            const processed: FetchError = received[0];
            expect(processed).toBeInstanceOf(PathValidationError);
            expect(processed.message).toBe('Invalid request path');
          }
        );
      });
    });

    describe('when validatePath is disabled or not provided', () => {
      it('should not sanitize paths when validatePath is false', async () => {
        const { backendSrv } = getTestContext();
        const maliciousUrl = '/api/../admin/secrets';

        const promise = backendSrv.get(maliciousUrl, undefined, undefined, { validatePath: false });

        await expect(promise).resolves.toBeDefined();
      });

      it('should not sanitize paths when validatePath is not provided', async () => {
        const { backendSrv } = getTestContext();
        const maliciousUrl = '/api/../admin/secrets';

        const promise = backendSrv.get(maliciousUrl);

        await expect(promise).resolves.toBeDefined();
      });

      it('should preserve paths when only other options are provided', async () => {
        const { backendSrv } = getTestContext();
        const maliciousUrl = '/api/../admin/secrets';

        const promise = backendSrv.delete(maliciousUrl, undefined, { showErrorAlert: false });

        await expect(promise).resolves.toBeDefined();
      });
    });

    describe('with complex validatePath scenarios', () => {
      it('should handle URL encoded traversal attacks', async () => {
        const { backendSrv } = getTestContext();
        const encodedUrl = '/api/%252e%252e/admin';

        const promise = backendSrv.get(encodedUrl, undefined, undefined, { validatePath: true });

        await expect(promise).rejects.toThrow(PathValidationError);
      });

      it('should preserve paths with legitimate dots and query parameters', async () => {
        const { backendSrv, parseRequestOptionsMock } = getTestContext();
        const safeUrl = '/api/file.json?version=1.2.3&format=compact';

        const promise = backendSrv.get(safeUrl, undefined, undefined, { validatePath: true });

        await expect(promise).resolves.toBeDefined();
        expect(parseRequestOptionsMock).toHaveBeenCalledWith(
          expect.objectContaining({
            url: '/api/file.json?version=1.2.3&format=compact', // legitimate dots and query params should be preserved
            method: 'GET',
            validatePath: true,
          })
        );
      });

      it('should work with other options combined', async () => {
        const { backendSrv, parseRequestOptionsMock } = getTestContext();
        const safeUrl = '/api/dashboard/save';

        const promise = backendSrv.post(
          safeUrl,
          { dashboard: 'data' },
          {
            validatePath: true,
            showErrorAlert: false,
            showSuccessAlert: true,
          }
        );

        await expect(promise).resolves.toBeDefined();
        expect(parseRequestOptionsMock).toHaveBeenCalledWith(
          expect.objectContaining({
            url: '/api/dashboard/save',
            method: 'POST',
            validatePath: true,
            showErrorAlert: false,
            showSuccessAlert: true,
          })
        );
      });
    });
  });

  describe('chunked', () => {
    beforeEach(() => {
      // we do a bunch of console.log in the chunked function
      jest.spyOn(console, 'log').mockImplementation(() => {});
    });

    afterEach(() => {
      jest.resetAllMocks();
    });

    describe('when making a successful chunked request', () => {
      it('then it should return chunks of data', async () => {
        const url = '/api/chunked-data';
        const { backendSrv, fromFetchMock } = getTestContext({ url });

        // Mock a ReadableStream with chunks
        const chunks = [new Uint8Array([1, 2, 3]), new Uint8Array([4, 5, 6]), new Uint8Array([7, 8, 9])];

        let chunkIndex = 0;
        const mockReader = {
          read: jest.fn().mockImplementation(() => {
            if (chunkIndex < chunks.length) {
              return Promise.resolve({
                done: false,
                value: chunks[chunkIndex++],
              });
            }
            return Promise.resolve({ done: true, value: undefined });
          }),
          cancel: jest.fn(),
        };

        const mockBody = {
          getReader: jest.fn().mockReturnValue(mockReader),
        };

        const mockResponse = {
          ok: true,
          status: 200,
          statusText: 'OK',
          headers: [],
          body: mockBody,
          url,
          type: 'basic',
          redirected: false,
        };

        fromFetchMock.mockReturnValue(of(mockResponse));

        const options = { url, method: 'GET' };

        await expect(backendSrv.chunked(options)).toEmitValuesWith((received) => {
          const { body, ...rest } = mockResponse;
          const config = { ...options };
          const expected = { ...rest, config };
          expect(received).toHaveLength(4); // 3 chunks + 1 final response
          expect(received[0]).toEqual({ ...expected, data: new Uint8Array([1, 2, 3]) });
          expect(received[1]).toEqual({ ...expected, data: new Uint8Array([4, 5, 6]) });
          expect(received[2]).toEqual({ ...expected, data: new Uint8Array([7, 8, 9]) });
          expect(received[3]).toEqual({ ...expected, data: undefined });
          expect(mockReader.read).toHaveBeenCalledTimes(4);
        });
      });
    });

    describe('when request is cancelled', () => {
      it('then it should abort the request and cancel the reader', async () => {
        jest.useFakeTimers();
        const url = '/api/chunked-data';
        const { backendSrv, fromFetchMock } = getTestContext({ url });

        const mockReader = {
          read: jest.fn().mockImplementation(() => {
            return new Promise(() => {}); // Never resolves
          }),
          cancel: jest.fn(),
        };

        const mockBody = {
          getReader: jest.fn().mockReturnValue(mockReader),
        };

        const mockResponse = {
          ok: true,
          status: 200,
          statusText: 'OK',
          headers: [],
          body: mockBody,
          url,
          type: 'basic',
          redirected: false,
        };

        fromFetchMock.mockReturnValue(of(mockResponse));

        const options = { url, method: 'GET' };

        const subscription = backendSrv.chunked(options).subscribe();

        // Cancel the request
        subscription.unsubscribe();

        // Fast-forward until all timers have been executed
        jest.advanceTimersByTime(100);

        expect(mockReader.cancel).toHaveBeenCalled();
      });
    });

    describe('when request is cancelled by requestId', () => {
      const setup = () => {
        const url = '/api/chunked-data';
        const { backendSrv, fromFetchMock } = getTestContext({ url });
        const mockReader = { read: jest.fn(() => new Promise(() => {})), cancel: jest.fn() };
        fromFetchMock.mockReturnValue(
          of({
            ok: true,
            status: 200,
            statusText: 'OK',
            headers: [],
            body: { getReader: jest.fn().mockReturnValue(mockReader) },
            url,
            type: 'basic',
            redirected: false,
          })
        );
        const errors: unknown[] = [];
        backendSrv.chunked({ url, method: 'GET', requestId: 'A' }).subscribe({ error: (e) => errors.push(e) });
        return { backendSrv, mockReader, errors };
      };

      it('then a new request with the same requestId cancels it', () => {
        const { backendSrv, mockReader, errors } = setup();

        backendSrv.resolveCancelerIfExists('A');

        expect(mockReader.cancel).toHaveBeenCalled();
        expect(errors).toEqual([expect.objectContaining({ cancelled: true, type: DataQueryErrorType.Cancelled })]);
      });

      it('then cancelAllInFlightRequests cancels it', () => {
        const { backendSrv, mockReader, errors } = setup();

        backendSrv.cancelAllInFlightRequests();

        expect(mockReader.cancel).toHaveBeenCalled();
        expect(errors).toEqual([expect.objectContaining({ cancelled: true })]);
      });

      it('then another requestId does not cancel it', () => {
        const { backendSrv, mockReader, errors } = setup();

        backendSrv.resolveCancelerIfExists('B');

        expect(mockReader.cancel).not.toHaveBeenCalled();
        expect(errors).toEqual([]);
      });
    });

    describe('when request throws an error', () => {
      it('then it should complete immediately', async () => {
        const url = '/api/chunked-data';
        const { backendSrv, fromFetchMock } = getTestContext({ url });

        fromFetchMock.mockReturnValue(throwError(() => new Error('Server error')));

        const options = { url, method: 'GET' };

        await expect(backendSrv.chunked(options)).toEmitValuesWith((received) => {
          expect(received).toHaveLength(1);

          const error: FetchError = received[0];

          expect(error).toBeInstanceOf(Error);
          expect(error.message).toEqual('Server error');
        });
      });
    });

    describe('when response has no body', () => {
      it('then it should complete immediately', async () => {
        const url = '/api/chunked-data';
        const { backendSrv, fromFetchMock } = getTestContext({ url });

        const mockResponse = {
          ok: true,
          status: 200,
          statusText: 'OK',
          headers: [],
          body: null,
          url,
          type: 'basic',
          redirected: false,
        };

        fromFetchMock.mockReturnValue(of(mockResponse));

        const options = { url, method: 'GET' };

        await expect(backendSrv.chunked(options)).toEmitValuesWith((received) => {
          const { body, ...rest } = mockResponse;
          const config = { ...options };
          const expected = { ...rest, config };
          expect(received).toHaveLength(1);
          expect(received[0]).toEqual({ ...expected, data: undefined });
        });
      });
    });

    describe('when validatePath is true and url is malicious', () => {
      it('then it should throw an PathValidationError', async () => {
        const url = '/api/users/%2e%2e/admin';
        const { backendSrv, fromFetchMock } = getTestContext({ url });

        const mockResponse = {
          ok: true,
          status: 200,
          statusText: 'OK',
          headers: [],
          body: null,
          url,
          type: 'basic',
          redirected: false,
        };

        fromFetchMock.mockReturnValue(of(mockResponse));

        const options = { url, method: 'GET', validatePath: true };

        await expect(backendSrv.chunked(options)).toEmitValuesWith((received) => {
          expect(received).toHaveLength(1);

          const error: FetchError = received[0];

          expect(error).toBeInstanceOf(PathValidationError);
          expect(error.message).toEqual('Invalid request path');
        });
      });
    });

    describe('when validatePath is true and url is not malicious', () => {
      it('then it should return correct chunks', async () => {
        const url = '/api/chunked-data';
        const { backendSrv, fromFetchMock } = getTestContext({ url });

        const mockResponse = {
          ok: true,
          status: 200,
          statusText: 'OK',
          headers: [],
          body: null,
          url,
          type: 'basic',
          redirected: false,
        };

        fromFetchMock.mockReturnValue(of(mockResponse));

        const options = { url, method: 'GET', validatePath: true };

        await expect(backendSrv.chunked(options)).toEmitValuesWith((received) => {
          const { body, ...rest } = mockResponse;
          const config = { ...options };
          const expected = { ...rest, config };
          expect(received).toHaveLength(1);
          expect(received[0]).toEqual({ ...expected, data: undefined });
        });
      });
    });

    describe('when validatePath is false and url is malicious', () => {
      it('then it should return correct chunks', async () => {
        const url = '/api/users/%2e%2e/admin';
        const { backendSrv, fromFetchMock } = getTestContext({ url });

        const mockResponse = {
          ok: true,
          status: 200,
          statusText: 'OK',
          headers: [],
          body: null,
          url,
          type: 'basic',
          redirected: false,
        };

        fromFetchMock.mockReturnValue(of(mockResponse));

        const options = { url, method: 'GET', validatePath: false };

        await expect(backendSrv.chunked(options)).toEmitValuesWith((received) => {
          const { body, ...rest } = mockResponse;
          const config = { ...options };
          const expected = { ...rest, config };
          expect(received).toHaveLength(1);
          expect(received[0]).toEqual({ ...expected, data: undefined });
        });
      });
    });
  });
});
