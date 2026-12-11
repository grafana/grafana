import { type NavModelItem, type NavModel } from '@grafana/data';
import { t } from '@grafana/i18n';
import { featureEnabled } from '@grafana/runtime';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { TeamPermissionLevel } from 'app/types/acl';
import { type Team } from 'app/types/teams';
import userProfilePng from 'img/user_profile.png';

const loadingTeam = {
  avatarUrl: userProfilePng,
  id: 1,
  uid: '',
  name: 'Loading',
  email: 'loading',
  memberCount: 0,
  permission: TeamPermissionLevel.Member,
  accessControl: { isEditor: false },
  orgId: 0,
  updated: '',
  isProvisioned: false,
};

export function canListTeamRoles(team: Team): boolean {
  return (
    contextSrv.licensedAccessControlEnabled() &&
    contextSrv.hasPermissionInMetadata(AccessControlAction.ActionTeamsRolesList, team) &&
    contextSrv.hasPermission(AccessControlAction.ActionRolesList)
  );
}

// SCIM sets the members of provisioned teams, and would undo memberships added by external group sync.
export function isTeamManagedByScim(team: Team): boolean {
  return team.isProvisioned;
}

export function buildNavModel(team: Team): NavModelItem {
  // Means team is not loaded yet and we have just a placeholder team object
  const isLoadingTeam = team === loadingTeam;
  const children: NavModelItem[] = [];

  // With RBAC this tab will always be available (but not always editable).
  // It keeps the settings URL so existing links continue to work.
  children.push({
    active: false,
    icon: 'info-circle',
    id: `team-settings-${team.uid}`,
    text: t('teams.build-nav-model.nav-model.text.team-details', 'Team details'),
    url: `org/teams/edit/${team.uid}/settings`,
  });

  // While team is loading we leave the members tab
  // With RBAC the Members tab is available when user has ActionTeamsPermissionsRead for this team
  if (isLoadingTeam || contextSrv.hasPermissionInMetadata(AccessControlAction.ActionTeamsPermissionsRead, team)) {
    children.push({
      active: false,
      icon: 'users-alt',
      id: `team-members-${team.uid}`,
      text: t('teams.build-nav-model.text.members', 'Members'),
      url: `org/teams/edit/${team.uid}/members`,
    });
  }

  if (!isLoadingTeam && canListTeamRoles(team)) {
    children.push({
      active: false,
      icon: 'key-skeleton-alt',
      id: `team-roles-${team.uid}`,
      text: t('teams.build-nav-model.text.roles', 'Roles'),
      url: `org/teams/edit/${team.uid}/roles`,
    });
  }

  children.push({
    active: false,
    icon: 'sliders-v-alt',
    id: `team-preferences-${team.uid}`,
    text: t('teams.build-nav-model.text.preferences', 'Preferences'),
    url: `org/teams/edit/${team.uid}/preferences`,
  });

  // If team is loading we won't show this which is probably fine so we don't end up with bad urls.
  if (!isLoadingTeam && contextSrv.hasPermissionInMetadata(AccessControlAction.ActionTeamsRead, team)) {
    children.push({
      active: false,
      icon: 'folder-open',
      id: `team-folders-${team.uid}`,
      text: t('teams.build-nav-model.team-folders.text.folders', 'Folders'),
      url: `org/teams/edit/${team.uid}/folders`,
    });
  }

  // The tab is license-gated for both Legacy and RBAC; while the team is still loading we keep it,
  // with RBAC it needs ActionTeamsPermissionsRead for this team.
  if (
    featureEnabled('teamsync') &&
    !isTeamManagedByScim(team) &&
    (isLoadingTeam || contextSrv.hasPermissionInMetadata(AccessControlAction.ActionTeamsPermissionsRead, team))
  ) {
    children.push({
      active: false,
      icon: 'sync',
      id: `team-groupsync-${team.uid}`,
      text: t('teams.build-nav-model.team-group-sync.text.external-group-sync', 'External group sync'),
      url: `org/teams/edit/${team.uid}/groupsync`,
    });
  }

  return {
    img: team.avatarUrl,
    id: 'team-' + team.uid,
    subTitle: t('teams.build-nav-model.nav-model.subTitle.manage-members-and-settings', 'Manage members and settings'),
    url: `org/teams/edit/${team.uid}`,
    text: team.name,
    children,
  };
}

export function getTeamLoadingNav(pageName: string): NavModel {
  const main = buildNavModel(loadingTeam);

  let node: NavModelItem;

  // find active page
  for (const child of main.children!) {
    if (child.id!.indexOf(pageName) > 0) {
      child.active = true;
      node = child;
      break;
    }
  }

  return {
    main: main,
    node: node!,
  };
}
