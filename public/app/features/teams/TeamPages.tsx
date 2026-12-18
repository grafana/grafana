import { createSelector } from '@reduxjs/toolkit';
import { memo, useRef } from 'react';
import { useParams } from 'react-router-dom-v5-compat';

import { featureEnabled } from '@grafana/runtime';
import { Page } from 'app/core/components/Page/Page';
import { getNavModel } from 'app/core/selectors/navModel';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { type StoreState, useSelector } from 'app/types/store';

import { TeamDetails } from './TeamDetails';
import { TeamFolders } from './TeamFolders';
import TeamGroupSync from './TeamGroupSync';
import TeamPermissions from './TeamPermissions';
import { TeamPreferences } from './TeamPreferences';
import { TeamRoles } from './TeamRoles';
import { useGetTeam } from './hooks';
import { canListTeamRoles, getTeamLoadingNav, isTeamManagedByScim } from './state/navModel';

type TeamPageRouteParams = {
  uid: string;
  page?: string;
};

enum PageTypes {
  // Shows the team details; the URL segment is kept for existing links.
  Settings = 'settings',
  Members = 'members',
  Roles = 'roles',
  Preferences = 'preferences',
  Folders = 'folders',
  GroupSync = 'groupsync',
}

function getPageType(page: string | undefined): PageTypes | undefined {
  switch (page) {
    case PageTypes.Members:
      return PageTypes.Members;
    case PageTypes.Settings:
      return PageTypes.Settings;
    case PageTypes.Roles:
      return PageTypes.Roles;
    case PageTypes.Preferences:
      return PageTypes.Preferences;
    case PageTypes.Folders:
      return PageTypes.Folders;
    case PageTypes.GroupSync:
      return PageTypes.GroupSync;
    default:
      return undefined;
  }
}

const pageNavSelector = createSelector(
  [
    (state: StoreState) => state.navIndex,
    (_state: StoreState, pageName: PageTypes) => pageName,
    (_state: StoreState, _pageName: PageTypes, teamUid: string) => teamUid,
  ],
  (navIndex, pageName, teamUid) => {
    const teamLoadingNav = getTeamLoadingNav(pageName);
    return getNavModel(navIndex, `team-${pageName}-${teamUid}`, teamLoadingNav).main;
  }
);

const TeamPages = memo(() => {
  const isSyncEnabled = useRef(featureEnabled('teamsync'));
  const { uid: teamUid = '', page } = useParams<TeamPageRouteParams>();

  const { data: team, isLoading } = useGetTeam({ uid: teamUid });

  const requestedPage = getPageType(page) ?? PageTypes.Settings;
  // Some tabs depend on the license, permissions or provisioning, so fall back to the details when they aren't shown.
  const unavailable =
    !!team &&
    ((requestedPage === PageTypes.Roles && !canListTeamRoles(team)) ||
      (requestedPage === PageTypes.GroupSync && isTeamManagedByScim(team)));
  const currentPage = unavailable ? PageTypes.Settings : requestedPage;
  const pageNav = useSelector((state) => pageNavSelector(state, currentPage, teamUid));

  const renderPage = () => {
    const canReadTeam = contextSrv.hasPermissionInMetadata(AccessControlAction.ActionTeamsRead, team!);
    const canReadTeamPermissions = contextSrv.hasPermissionInMetadata(
      AccessControlAction.ActionTeamsPermissionsRead,
      team!
    );
    const canWriteTeamPermissions = contextSrv.hasPermissionInMetadata(
      AccessControlAction.ActionTeamsPermissionsWrite,
      team!
    );

    switch (currentPage) {
      case PageTypes.Members:
        if (canReadTeamPermissions) {
          return <TeamPermissions team={team!} />;
        }
        return null;
      case PageTypes.Settings:
        return canReadTeam && <TeamDetails team={team!} />;
      case PageTypes.Roles:
        return canListTeamRoles(team!) && <TeamRoles team={team!} />;
      case PageTypes.Preferences:
        return canReadTeam && <TeamPreferences team={team!} />;
      case PageTypes.Folders:
        return canReadTeam && <TeamFolders teamUid={teamUid} />;
      case PageTypes.GroupSync:
        if (isSyncEnabled.current && canReadTeamPermissions) {
          return <TeamGroupSync isReadOnly={!canWriteTeamPermissions} teamUid={teamUid} />;
        }
    }

    return null;
  };

  return (
    <Page navId="teams" pageNav={pageNav}>
      <Page.Contents isLoading={isLoading}>{team && Object.keys(team).length !== 0 && renderPage()}</Page.Contents>
    </Page>
  );
});

TeamPages.displayName = 'TeamPages';

export default TeamPages;
