import { connect, type ConnectedProps } from 'react-redux';
import { useMount } from 'react-use';

import { PluginExtensionPoints } from '@grafana/data';
import { Trans } from '@grafana/i18n';
import { usePluginComponents } from '@grafana/runtime';
import { Stack, Text } from '@grafana/ui';
import { Page } from 'app/core/components/Page/Page';
import { type StoreState } from 'app/types/store';

import { SharedPreferences } from '../../core/components/SharedPreferences/SharedPreferences';

import { UserDashboardPreferences } from './UserDashboardPreferences';
import UserOrganizations from './UserOrganizations';
import UserProfileEditForm from './UserProfileEditForm';
import { UserProfileEditTabs } from './UserProfileEditTabs';
import UserSessions from './UserSessions';
import { UserTeams } from './UserTeams';
import { changeUserOrg, initUserProfilePage, revokeUserSession, updateUserProfile } from './state/actions';

interface OwnProps {}

function mapStateToProps(state: StoreState) {
  const userState = state.user;
  const { user, teams, orgs, sessions, teamsAreLoading, orgsAreLoading, sessionsAreLoading, isUpdating } = userState;
  return {
    orgsAreLoading,
    sessionsAreLoading,
    teamsAreLoading,
    orgs,
    sessions,
    teams,
    isUpdating,
    user,
  };
}

const mapDispatchToProps = {
  initUserProfilePage,
  revokeUserSession,
  changeUserOrg,
  updateUserProfile,
};

const connector = connect(mapStateToProps, mapDispatchToProps);

export type Props = OwnProps & ConnectedProps<typeof connector>;

export function UserProfileEditPage({
  orgsAreLoading,
  sessionsAreLoading,
  teamsAreLoading,
  initUserProfilePage,
  orgs,
  sessions,
  teams,
  isUpdating,
  user,
  revokeUserSession,
  changeUserOrg,
  updateUserProfile,
}: Props) {
  useMount(() => initUserProfilePage());

  const { components, isLoading } = usePluginComponents({
    extensionPointId: PluginExtensionPoints.UserProfileTab,
  });
  const userResourceUri = user?.uid ? `user-${user.uid}` : 'user';
  return (
    <Page navId="profile/settings">
      <Page.Contents isLoading={!user || isLoading}>
        <UserProfileEditTabs components={components}>
          <Stack direction="column" gap={6} data-testid="user-profile-edit-page">
            <UserProfileEditForm updateProfile={updateUserProfile} isSavingUser={isUpdating} user={user} />

            <SharedPreferences
              resourceUri={userResourceUri}
              preferenceType="user"
              legend={
                <Text element="h2" variant="h2">
                  <Trans i18nKey="shared-preferences.title">Preferences</Trans>
                </Text>
              }
            />

            <UserDashboardPreferences />

            <UserTeams
              isLoading={teamsAreLoading}
              teams={teams}
              heading={
                <Text element="h2" variant="h2">
                  <Trans i18nKey="profile.user-teams.teams">Teams</Trans>
                </Text>
              }
            />

            <UserOrganizations
              isLoading={orgsAreLoading}
              setUserOrg={changeUserOrg}
              orgs={orgs}
              user={user}
              heading={
                <Text variant="h2" element="h2">
                  <Trans i18nKey="user-orgs.title">Organizations</Trans>
                </Text>
              }
            />

            <UserSessions
              isLoading={sessionsAreLoading}
              revokeUserSession={revokeUserSession}
              sessions={sessions}
              heading={
                <Text variant="h2" element="h2">
                  <Trans i18nKey="profile.user-sessions.sessions">Sessions</Trans>
                </Text>
              }
            />
          </Stack>
        </UserProfileEditTabs>
      </Page.Contents>
    </Page>
  );
}

export default connector(UserProfileEditPage);
