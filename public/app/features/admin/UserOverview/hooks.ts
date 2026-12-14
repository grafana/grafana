import { skipToken } from '@reduxjs/toolkit/query';
import { useCallback, useMemo, useRef, useState } from 'react';

import { useGetOrgUsersForCurrentOrgQuery, useGetUserByIdQuery, useGetUserTeamsQuery } from 'app/api/clients/legacy';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import { type OrgUser, type UserDTO } from 'app/types/user';

/** The fields the page shows for any user, whichever of the two sources the viewer may read. */
export interface OverviewUser {
  id: number;
  uid: string;
  login: string;
  name: string;
  email: string;
  avatarUrl?: string;
  isDisabled: boolean;
  isProvisioned: boolean;
  isExternal: boolean;
  authLabels: string[];
  createdAt?: string;
  lastSeenAt?: string;
}

function toOverviewUser(profile?: UserDTO, member?: OrgUser): OverviewUser | undefined {
  const source = profile ?? member;
  if (!source) {
    return undefined;
  }
  const { uid, login, name, email, avatarUrl, isDisabled } = source;
  return {
    id: 'userId' in source ? source.userId : source.id,
    uid,
    login,
    name,
    email,
    avatarUrl,
    isDisabled,
    isProvisioned: !!source.isProvisioned,
    // Only the account says whether the login is external; a membership lists its auth providers.
    isExternal: profile ? !!profile.isExternal : !!source.authLabels?.length,
    authLabels: source.authLabels ?? [],
    createdAt: profile?.createdAt ?? member?.created,
    lastSeenAt: member?.lastSeenAt,
  };
}

/**
 * Loads a user from two independent sources: the global account (`users:read`) and the
 * membership in the current organization (`org.users:read`). Either one is enough to show the page.
 *
 * @param uid The route parameter: the user's UID, or the numerical ID that older links carry.
 */
export function useUserOverview(uid: string) {
  // The backend reads an all-digit parameter as the numerical ID, so the membership lookup does the same.
  const id = /^\d+$/.test(uid) ? Number(uid) : 0;
  const account = useGetUserByIdQuery(
    contextSrv.hasPermission(AccessControlAction.UsersRead) ? { userId: uid } : skipToken
  );
  const members = useGetOrgUsersForCurrentOrgQuery(
    contextSrv.hasPermission(AccessControlAction.OrgUsersRead)
      ? { ...(id ? { userId: id } : { userUid: uid }), limit: 1 }
      : skipToken
  );
  const profile = account.currentData;
  const rows = members.currentData;
  const member = rows?.find((row) => (id ? row.userId === id : row.uid === uid));
  const user = useMemo(() => toOverviewUser(profile, member), [profile, member]);

  return {
    user,
    profile,
    member,
    account,
    members,
    isNotMember: rows?.length === 0,
    // A server without the user filter returns other users, which says nothing about this one.
    isMembershipUnknown: !!rows?.length && !member,
  };
}

export interface UserTeam {
  uid: string;
  /** Legacy numeric id: the team roles API is keyed by it. */
  id?: number;
  name: string;
  email: string;
}

/**
 * The teams a user belongs to in the current organization.
 */
export function useUserTeams(uid: string | undefined, { skip = false } = {}) {
  // The Kubernetes teams flag does not guarantee that standalone IAM serves the custom searchTeams route.
  const memberships = useGetUserTeamsQuery(uid && !skip ? { userId: uid } : skipToken);

  const teams = useMemo<UserTeam[] | undefined>(
    () =>
      memberships.currentData?.map((team) => ({
        uid: team.uid,
        id: team.id,
        name: team.name,
        email: team.email ?? '',
      })),
    [memberships.currentData]
  );

  const { isLoading, error } = memberships;
  return { teams, isLoading, error };
}

/** Clears the previous failure and resolves to whether the action succeeded. Never rejects. */
export type RunAction = (action: Promise<unknown>) => Promise<boolean>;

/** Keeps the failure of the latest user action for display. */
export function useAction(): { run: RunAction; error: unknown } {
  const [error, setError] = useState<unknown>();
  const latestAction = useRef(0);
  const run = useCallback<RunAction>((action) => {
    const actionId = ++latestAction.current;
    setError(undefined);
    return action.then(
      () => true,
      (failure: unknown) => {
        if (actionId === latestAction.current) {
          setError(failure);
        }
        return false;
      }
    );
  }, []);

  return { run, error };
}
