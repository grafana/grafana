import { from, map, throwError } from 'rxjs';

import { type CurrentUserDTO, OrgRole } from '@grafana/data';
import {
  type BackendSrv,
  type BackendSrvRequest,
  config,
  invalidateAPIDiscovery,
  setBackendSrv,
} from '@grafana/runtime';
import { setAPIDiscoveryForTesting } from '@grafana/runtime/internal';
import { ANNOTATION_API_GROUP } from 'app/api/clients/annotation/v0alpha1/types';

import { isAnnotationApiAvailable } from './isAnnotationApiAvailable';

const annotationGroup = { group: ANNOTATION_API_GROUP, versions: ['v0alpha1'], preferredVersion: 'v0alpha1' };

const servedGroupList = {
  groups: [
    {
      name: ANNOTATION_API_GROUP,
      versions: [{ groupVersion: `${ANNOTATION_API_GROUP}/v0alpha1`, version: 'v0alpha1' }],
      preferredVersion: { groupVersion: `${ANNOTATION_API_GROUP}/v0alpha1`, version: 'v0alpha1' },
    },
  ],
};

const backendFetch = jest.fn();
const originalUser = config.bootData.user;

function failDiscovery() {
  backendFetch.mockImplementation(() => throwError(() => ({ status: 500, data: {}, config: {} })));
}

function serveDiscovery() {
  backendFetch.mockImplementation(({ url }: BackendSrvRequest) =>
    from(
      url === '/apis' ? Promise.resolve(servedGroupList) : Promise.reject({ status: 404, data: {}, config: {} })
    ).pipe(map((data) => ({ data })))
  );
}

beforeEach(() => {
  jest.clearAllMocks();
  invalidateAPIDiscovery();
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  config.bootData.user = { isSignedIn: true, orgRole: OrgRole.Viewer } as CurrentUserDTO;
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  setBackendSrv({ fetch: backendFetch } as unknown as BackendSrv);
});

afterAll(() => {
  invalidateAPIDiscovery();
  config.bootData.user = originalUser;
});

describe('isAnnotationApiAvailable', () => {
  it('resolves true when the annotation API group is served', async () => {
    setAPIDiscoveryForTesting([annotationGroup]);

    await expect(isAnnotationApiAvailable()).resolves.toBe(true);
  });

  it('resolves false when the annotation API group is not served', async () => {
    setAPIDiscoveryForTesting([]);

    await expect(isAnnotationApiAvailable()).resolves.toBe(false);
  });

  it('resolves false while discovery cannot answer, and asks again on the next call', async () => {
    failDiscovery();

    await expect(isAnnotationApiAvailable()).resolves.toBe(false);

    serveDiscovery();

    await expect(isAnnotationApiAvailable()).resolves.toBe(true);
  });
});
