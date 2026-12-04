import { useEffect } from 'react';

import { config } from '@grafana/runtime';
import { getBackendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { getUserOrganizations, setUserOrganization } from 'app/features/org/state/actions';
import { useDispatch, useSelector } from 'app/types/store';
import { type UserOrg } from 'app/types/user';

/** The organizations the user belongs to, and a way to switch to one of them. */
export function useOrganizations({ enabled = true }: { enabled?: boolean } = {}) {
  const dispatch = useDispatch();
  const orgs = useSelector((state) => state.organization.userOrgs);

  const switchOrganization = async (org: UserOrg) => {
    try {
      // Await so /api/user/using/:orgId completes before navigation
      await dispatch(setUserOrganization(org.orgId));
    } catch {
      // backendSrv shows the error toast; abort so we don't reload into the wrong org
      return;
    }
    // Plain reload to root: the POST above persisted the switch server-side, so re-bootstrap lands in
    // the new org without the ?orgId redirect path, which breaks under gateway/JWT auth
    // Firefox reports fetches aborted by navigation as errors; cancel them first so nothing renders a failure.
    getBackendSrv().cancelAllInFlightRequests();
    window.location.assign(`${config.appSubUrl}/`);
  };

  useEffect(() => {
    if (
      enabled &&
      contextSrv.isSignedIn &&
      !(contextSrv.user.authenticatedBy === 'apikey' || contextSrv.user.authenticatedBy === 'render')
    ) {
      dispatch(getUserOrganizations());
    }
  }, [dispatch, enabled]);

  return { orgs, switchOrganization };
}
