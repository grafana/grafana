import { useEffect } from 'react';

import {
  useFlagGrafanaNavigationAdminSubNav,
  useFlagGrafanaNavigationInfoArchRefresh,
} from '@grafana/runtime/internal';

import { contextSrv } from '../../../services/context_srv';

import { reportNavFlagExposuresOnce } from './navExperiment';

/**
 * Reports which arm of each nav flag the user is in. It runs from the chrome rather than the mega
 * menu so users who never open the menu are counted in the denominator too.
 */
export function useNavFlagExposures(enabled: boolean) {
  const infoArchRefresh = useFlagGrafanaNavigationInfoArchRefresh();
  const adminSubNav = useFlagGrafanaNavigationAdminSubNav();

  useEffect(() => {
    if (enabled && contextSrv.isSignedIn) {
      reportNavFlagExposuresOnce({ infoArchRefresh, adminSubNav });
    }
  }, [enabled, infoArchRefresh, adminSubNav]);
}
