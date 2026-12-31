import { type CurrentUserInfo } from '@grafana/api-clients/rtkq/iam/v0alpha1';

import { fetchWhoami, IdentityType, initUserFromMT, NO_IDENTITY, userFromWhoami } from './user';

const whoamiUrl = '/apis/iam.grafana.app/v0alpha1/whoami';

const whoamiAnonymous: CurrentUserInfo = {
  identity: { type: IdentityType.Anonymous, name: '' },
  displayName: 'Anonymous',
  avatarURL: '/avatar/0000000000000000000000000000000000000000000000000000000000000000',
  namespace: 'default',
  role: 'Viewer',
};

const whoamiUser: CurrentUserInfo = {
  identity: { type: IdentityType.User, name: 'u000000001' },
  displayName: 'Test User',
  avatarURL: '/avatar/0000000000000000000000000000000000000000000000000000000000000001',
  internalId: 1,
  namespace: 'default',
  role: 'Admin',
  authenticatedBy: 'password',
  email: 'test.user@example.com',
  username: 'testuser',
};

const whoamiRender: CurrentUserInfo = {
  identity: { type: IdentityType.Render, name: '0' },
  displayName: 'Render',
  role: 'Admin',
};

const signedOutUser = { isSignedIn: false };
const anonymousUser = { isSignedIn: false, orgRole: whoamiAnonymous.role };

const unauthorizedResponse: Partial<Response> = { ok: false, status: 401 };
const serverErrorResponse: Partial<Response> = { ok: false, status: 500 };
const okResponseWith = (whoami: CurrentUserInfo): Partial<Response> => ({
  ok: true,
  status: 200,
  json: async () => whoami,
});

const originalFetch = global.fetch;

function mockFetchResponding(response: Partial<Response>) {
  const fetchMock = jest.fn().mockResolvedValue(response);
  global.fetch = fetchMock;
  return fetchMock;
}

afterEach(() => {
  global.fetch = originalFetch;
});

describe('userFromWhoami', () => {
  it('treats an anonymous identity as signed out but keeps its org role', () => {
    const whoami = whoamiAnonymous;

    const user = userFromWhoami(whoami);

    expect(user).toEqual(anonymousUser);
  });

  it.each([
    ['Admin', 'Admin'],
    ['Editor', 'Editor'],
    ['Viewer', 'Viewer'],
    ['None', 'None'],
    ['SomethingElse', ''],
    ['toString', ''],
    [undefined, ''],
  ])('maps whoami role %p to orgRole %p', (whoamiRole, expectedOrgRole) => {
    const whoami = { ...whoamiUser, role: whoamiRole };

    const user = userFromWhoami(whoami);

    expect(user.orgRole).toBe(expectedOrgRole);
  });

  it('treats a render identity as signed in', () => {
    const whoami = whoamiRender;
    const expectedRenderUser = { isSignedIn: true, uid: whoami.identity.name, orgRole: whoami.role };

    const user = userFromWhoami(whoami);

    expect(user).toMatchObject(expectedRenderUser);
  });

  it.each([
    IdentityType.Unauthenticated,
    IdentityType.Public,
    IdentityType.AccessPolicy,
    IdentityType.ServiceAccount,
    IdentityType.APIKey,
    IdentityType.Provisioning,
    IdentityType.Empty,
  ])('treats identity type %p as signed out', (nonSessionIdentityType) => {
    const whoami: CurrentUserInfo = { identity: { type: nonSessionIdentityType, name: 'x' }, displayName: 'x' };

    const user = userFromWhoami(whoami);

    expect(user).toEqual(signedOutUser);
  });
});

describe('fetchWhoami', () => {
  it('calls the cluster scoped whoami endpoint and returns the identity', async () => {
    const fetchMock = mockFetchResponding(okResponseWith(whoamiUser));

    const whoami = await fetchWhoami();

    expect(whoami).toEqual(whoamiUser);
    expect(fetchMock).toHaveBeenCalledWith(whoamiUrl);
  });

  it('returns the empty identity for a 401', async () => {
    mockFetchResponding(unauthorizedResponse);

    const whoami = await fetchWhoami();

    expect(whoami).toBe(NO_IDENTITY);
  });

  it('throws for any other error status', async () => {
    mockFetchResponding(serverErrorResponse);
    const expectedError = 'Unexpected whoami response: 500';

    const fetchingWhoami = fetchWhoami();

    await expect(fetchingWhoami).rejects.toThrow(expectedError);
  });
});

describe('initUserFromMT', () => {
  it('treats a 401 as signed out', async () => {
    mockFetchResponding(unauthorizedResponse);

    const user = await initUserFromMT();

    expect(user).toEqual(signedOutUser);
  });

  it('treats an anonymous whoami response as signed out but keeps its org role', async () => {
    mockFetchResponding(okResponseWith(whoamiAnonymous));

    const user = await initUserFromMT();

    expect(user).toEqual(anonymousUser);
  });

  it('maps a user whoami response to a signed in user', async () => {
    mockFetchResponding(okResponseWith(whoamiUser));
    const expectedSignedInUser = { isSignedIn: true, uid: whoamiUser.identity.name };

    const user = await initUserFromMT();

    expect(user).toMatchObject(expectedSignedInUser);
  });
});
