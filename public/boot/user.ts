import { type CurrentUserInfo } from '@grafana/api-clients/rtkq/iam/v0alpha1';
import { OrgRole, type CurrentUserDTO } from '@grafana/data';

/** @internal DO NOT USE!
 *  @see: https://github.com/grafana/authlib/blob/main/types/type.go#L16-L29
 */
export enum IdentityType {
  User = 'user',
  APIKey = 'api-key',
  ServiceAccount = 'service-account',
  Anonymous = 'anonymous',
  Render = 'render',
  Unauthenticated = 'unauthenticated',
  AccessPolicy = 'access-policy',
  Provisioning = 'provisioning',
  Public = 'public',
  Empty = '',
}

/** @internal DO NOT USE! */
export const NO_IDENTITY: CurrentUserInfo = {
  identity: { type: IdentityType.Empty, name: '' },
  displayName: '',
};

/** @internal DO NOT USE! */
export async function fetchWhoami(): Promise<CurrentUserInfo> {
  const resp = await fetch('/apis/iam.grafana.app/v0alpha1/whoami');

  if (resp.status === 401) {
    return NO_IDENTITY;
  }

  if (!resp.ok) {
    throw new Error(`Unexpected whoami response: ${resp.status}`);
  }

  return resp.json();
}

function isOrgRole(role: string | undefined): role is OrgRole {
  return Object.values(OrgRole).some((orgRole) => orgRole === role);
}

/** Maps /whoami API response to legacy Grafana bootdata user object.
 * @note Anonymous users also get a HTTP - 200 response, therefore the
 *       signed in status comes from authlib identity type, not just success.
 * @internal DO NOT USE! */
export function userFromWhoami(whoami: CurrentUserInfo): Partial<CurrentUserDTO> {
  switch (whoami.identity.type) {
    case IdentityType.User:
    case IdentityType.Render:
      return {
        isSignedIn: true,
        id: whoami.internalId ?? 0,
        uid: whoami.identity.name ?? '',
        name: whoami.displayName,
        email: whoami.email ?? '',
        login: whoami.username ?? '',
        authenticatedBy: whoami.authenticatedBy ?? '',
        orgId: 1,
        gravatarUrl: whoami.avatarURL ?? '',
        orgRole: isOrgRole(whoami.role) ? whoami.role : '',
      };

    case IdentityType.Anonymous:
      return {
        isSignedIn: false,
        orgRole: isOrgRole(whoami.role) ? whoami.role : '',
      };

    default:
      return { isSignedIn: false };
  }
}

export async function initUserFromMT(): Promise<Partial<CurrentUserDTO>> {
  return userFromWhoami(await fetchWhoami());
}
