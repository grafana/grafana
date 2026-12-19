import { useMemo } from 'react';
import { useParams } from 'react-router-dom-v5-compat';

import { type AlertmanagerAlert, type Silence } from 'app/plugins/datasource/alertmanager/types';

import { alertSilencesApi } from '../api/alertSilencesApi';
import { alertmanagerApi } from '../api/alertmanagerApi';
import { useAlertmanager } from '../state/AlertmanagerContext';
import { getDatasourceAPIUid } from '../utils/datasource';

import { isGranted } from './abilities/abilityUtils';
import { useSilenceAbility } from './abilities/alertmanager/useSilenceAbility';
import { SilenceAction } from './abilities/types';

interface UseSilenceViewDataResult {
  datasourceUid: string;
  isGrafanaAlertmanager: boolean;
  silence?: Silence;
  silencedAlerts: AlertmanagerAlert[];
  isLoading: boolean;
  error: unknown;
}

export function useSilenceViewData(): UseSilenceViewDataResult {
  const { id: silenceId = '' } = useParams();
  const { selectedAlertmanager: alertManagerSourceName = '', isGrafanaAlertmanager } = useAlertmanager();
  const datasourceUid = getDatasourceAPIUid(alertManagerSourceName);

  const {
    currentData: silence,
    isFetching,
    error,
  } = alertSilencesApi.endpoints.getSilence.useQuery({
    id: silenceId,
    datasourceUid,
    ruleMetadata: true,
    accessControl: true,
  });

  const previewAbility = useSilenceAbility({ action: SilenceAction.Preview });
  const canPreview = isGranted(previewAbility);

  const { currentData: alertManagerAlerts = [] } = alertmanagerApi.endpoints.getAlertmanagerAlerts.useQuery(
    {
      amSourceName: alertManagerSourceName,
      filter: { silenced: true, active: false, inhibited: false },
    },
    { skip: !canPreview }
  );

  const silencedAlerts = useMemo(() => {
    return alertManagerAlerts.filter((alert) => alert.status.silencedBy.includes(silenceId));
  }, [alertManagerAlerts, silenceId]);

  return {
    datasourceUid,
    isGrafanaAlertmanager,
    silence,
    silencedAlerts,
    isLoading: isFetching && !silence,
    error,
  };
}
