import { type ReactNode } from 'react';
import { useParams } from 'react-router-dom-v5-compat';

import { type IconName, isTruthy } from '@grafana/data';
import { t } from '@grafana/i18n';
import { featureEnabled } from '@grafana/runtime';
import { Page } from 'app/core/components/Page/Page';
import { LoadError } from 'app/core/components/RequestState/LoadState';
import { SharedPreferences } from 'app/core/components/SharedPreferences/SharedPreferences';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { type Team } from 'app/types/teams';

import { TeamDetails } from './TeamDetails';
import { TeamFolders } from './TeamFolders';
import TeamGroupSync from './TeamGroupSync';
import TeamPermissions from './TeamPermissions';
import { TeamRoles } from './TeamRoles';
import { useGetTeam } from './hooks';

type TeamPageRouteParams = {
  uid: string;
  page?: string;
};

interface TeamTab {
  /** The URL segment of the tab. */
  id: string;
  label: string;
  icon: IconName;
  render: () => ReactNode;
}

/**
 * The tabs that the viewer may open for this team, in display order. The first one is the default.
 *
 * @param uid The team as the page URL names it, which older links do by numerical ID.
 */
function getTabs(team: Team, uid: string): TeamTab[] {
  const can = (action: AccessControlAction) => contextSrv.hasPermissionInMetadata(action, team);
  const canRead = can(AccessControlAction.ActionTeamsRead);
  const canReadMembers = can(AccessControlAction.ActionTeamsPermissionsRead);
  const canListRoles =
    contextSrv.licensedAccessControlEnabled() &&
    can(AccessControlAction.ActionTeamsRolesList) &&
    contextSrv.hasPermission(AccessControlAction.ActionRolesList);

  const tabs: Array<TeamTab | false> = [
    {
      // The segment predates the tab's name and is kept for existing links.
      id: 'settings',
      label: t('teams.build-nav-model.nav-model.text.team-details', 'Team details'),
      icon: 'info-circle',
      render: () => <TeamDetails uid={uid} />,
    },
    canReadMembers && {
      id: 'members',
      label: t('teams.build-nav-model.text.members', 'Members'),
      icon: 'users-alt',
      render: () => <TeamPermissions team={team} />,
    },
    canListRoles && {
      id: 'roles',
      label: t('teams.build-nav-model.text.roles', 'Roles'),
      icon: 'key-skeleton-alt',
      render: () => <TeamRoles team={team} />,
    },
    canRead && {
      id: 'preferences',
      label: t('teams.build-nav-model.text.preferences', 'Preferences'),
      icon: 'sliders-v-alt',
      render: () => (
        <SharedPreferences
          resourceUri={`team-${team.uid}`}
          preferenceType="team"
          disabled={!can(AccessControlAction.ActionTeamsWrite)}
          // The tab already names the form.
          legend={null}
        />
      ),
    },
    canRead && {
      id: 'folders',
      label: t('teams.build-nav-model.team-folders.text.folders', 'Folders'),
      icon: 'folder-open',
      render: () => <TeamFolders teamUid={team.uid} />,
    },
    // SCIM sets the members of provisioned teams, and would undo memberships added by external group sync.
    featureEnabled('teamsync') &&
      !team.isProvisioned &&
      canReadMembers && {
        id: 'groupsync',
        label: t('teams.build-nav-model.team-group-sync.text.external-group-sync', 'External group sync'),
        icon: 'sync',
        render: () => (
          <TeamGroupSync teamUid={team.uid} isReadOnly={!can(AccessControlAction.ActionTeamsPermissionsWrite)} />
        ),
      },
  ];
  return tabs.filter(isTruthy);
}

export default function TeamPages() {
  const { uid = '', page } = useParams<TeamPageRouteParams>();
  const { currentData: team, isFetching, error } = useGetTeam({ uid });
  const tabs = team ? getTabs(team, uid) : [];
  // A tab that the viewer may not open falls back to the default.
  const active = tabs.find(({ id }) => id === page) ?? tabs.at(0);

  return (
    <Page
      navId="teams"
      pageNav={{
        text: team?.name ?? t('teams.team-pages.title', 'Team'),
        subTitle: t(
          'teams.build-nav-model.nav-model.subTitle.manage-members-and-settings',
          'Manage members and settings'
        ),
        img: team?.avatarUrl,
        url: `org/teams/edit/${uid}`,
        children: tabs.map(({ id, label, icon }) => ({
          text: label,
          icon,
          url: `org/teams/edit/${uid}/${id}`,
          active: id === active?.id,
        })),
      }}
    >
      <Page.Contents isLoading={!team && isFetching}>
        {active?.render()}
        {!team && Boolean(error) && <LoadError error={error} />}
      </Page.Contents>
    </Page>
  );
}
