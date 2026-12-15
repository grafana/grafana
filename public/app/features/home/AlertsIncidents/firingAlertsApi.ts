import { uniqBy } from 'lodash';

import { alertingApi } from 'app/features/alerting/unified/api/alertingApi';
import { alertmanagerApi } from 'app/features/alerting/unified/api/alertmanagerApi';
import { GRAFANA_RULES_SOURCE_NAME } from 'app/features/alerting/unified/utils/constants';
import { type AlertmanagerAlert, type Matcher } from 'app/plugins/datasource/alertmanager/types';

// Firing: active, and neither silenced nor inhibited.
const FIRING_ONLY = { active: true, silenced: false, inhibited: false };

export const firingAlertsApi = alertingApi.injectEndpoints({
  endpoints: (build) => ({
    /**
     * Firing Grafana-managed alerts that any entry of `requests` matches. Alertmanager ANDs the
     * matchers of a request, so each entry is a request of its own, and an alert several of them
     * return is listed once. One failed request fails the list.
     */
    getHomeFiringAlerts: build.query<AlertmanagerAlert[], { requests: Matcher[][] }>({
      queryFn: async ({ requests }, { dispatch }) => {
        try {
          const pages = await Promise.all(
            requests.map((matchers) =>
              dispatch(
                alertmanagerApi.endpoints.getAlertmanagerAlerts.initiate(
                  {
                    amSourceName: GRAFANA_RULES_SOURCE_NAME,
                    filter: { ...FIRING_ONLY, matchers },
                    showErrorAlert: false,
                  },
                  // The list owns the cache entry: its parts hold no subscription, and a refetch requests them again.
                  { subscribe: false, forceRefetch: true }
                )
              ).unwrap()
            )
          );
          return { data: uniqBy(pages.flat(), 'fingerprint') };
        } catch (error) {
          return { error };
        }
      },
      providesTags: ['AlertmanagerAlerts'],
    }),
  }),
});
