import { useCallback } from 'react';

import { t } from '@grafana/i18n';
import { legacyAPI } from 'app/api/clients/legacy';
import { Permissions } from 'app/core/components/AccessControl/Permissions';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { useDispatch } from 'app/types/store';
import { type Team } from 'app/types/teams';

type TeamPermissionsProps = {
  team: Team;
};

// TeamPermissions component replaces TeamMembers component when the accesscontrol feature flag is set
const TeamPermissions = (props: TeamPermissionsProps) => {
  const dispatch = useDispatch();
  // Members are written through the access-control API, which leaves the cached teams with their old member count.
  const refreshTeams = useCallback(() => {
    dispatch(legacyAPI.util.invalidateTags(['teams']));
  }, [dispatch]);

  let canSetPermissions = contextSrv.hasPermissionInMetadata(
    AccessControlAction.ActionTeamsPermissionsWrite,
    props.team
  );

  if (props.team.isProvisioned) {
    canSetPermissions = false;
  }

  return (
    <Permissions
      addPermissionTitle="Add member"
      buttonLabel="Add member"
      emptyLabel="There are no members in this team or you do not have the permissions to list the current members."
      resource="teams"
      resourceId={props.team.id}
      canSetPermissions={canSetPermissions}
      onPermissionsChange={refreshTeams}
      permissionTooltip={t(
        'teams.team-permissions.permission-tooltip',
        'Controls whether this member can manage the team. Admins can edit and delete the team and manage its members; Members can only view it. Both inherit the roles assigned to the team.'
      )}
    />
  );
};

export default TeamPermissions;
