import { TextLink } from '@grafana/ui';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

/** Links a login to the user page. Viewers who cannot open that page get the login as plain text. */
export function UserLink({ uid, login }: { uid: string; login: string }) {
  // Mirrors the access check of the user page route.
  const canOpen =
    contextSrv.hasPermission(AccessControlAction.OrgUsersRead) ||
    contextSrv.hasPermission(AccessControlAction.UsersRead);

  if (!canOpen) {
    return <>{login}</>;
  }
  return (
    <TextLink color="primary" inline={false} href={`/admin/users/edit/${uid}`}>
      {login}
    </TextLink>
  );
}
