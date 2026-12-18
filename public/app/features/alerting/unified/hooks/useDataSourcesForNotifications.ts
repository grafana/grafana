import { useMemo } from 'react';

import {
  type Alertmanager,
  type AlertmanagerDataSourceInstance,
  GRAFANA_BUILT_IN_ALERTMANAGER,
  useAlertmanagerDataSources,
} from '@grafana/alerting/internal';
import { AlertmanagerChoice } from 'app/plugins/datasource/alertmanager/types';

import { alertmanagerApi } from '../api/alertmanagerApi';
import { notificationsPermissions } from '../utils/alertmanagerPermissions';
import { hasBuiltInAlertmanagerReadAccess } from '../utils/datasource';

import { hasAnyPermission } from './abilities/abilityUtils';

const collator = new Intl.Collator();
const noAlertmanagers: Alertmanager[] = [];

export interface DataSourcesForNotificationsResult {
  items: Alertmanager[];
  isLoading: boolean;
  error?: Error;
}

interface NotificationsAccess {
  builtInAccess: boolean;
  externalAccess: boolean;
  /** `undefined` while the configuration loads or when it fails. It then behaves like `All`. */
  alertmanagersChoice?: AlertmanagerChoice;
}

function sendsToBuiltIn({ builtInAccess, alertmanagersChoice }: NotificationsAccess): boolean {
  return builtInAccess && alertmanagersChoice !== AlertmanagerChoice.External;
}

function sendsToExternal({ externalAccess, alertmanagersChoice }: NotificationsAccess): boolean {
  return externalAccess && alertmanagersChoice !== AlertmanagerChoice.Internal;
}

export function narrowToDataSourcesForNotifications(
  externals: AlertmanagerDataSourceInstance[],
  access: NotificationsAccess
): Alertmanager[] {
  const builtIn: Alertmanager[] = sendsToBuiltIn(access) ? [GRAFANA_BUILT_IN_ALERTMANAGER] : [];
  if (!sendsToExternal(access)) {
    return builtIn;
  }

  const receivingExternals = externals
    .filter((am) => am.handleGrafanaManagedAlerts)
    .sort((a, b) => collator.compare(a.name, b.name));

  return [...builtIn, ...receivingExternals];
}

/**
 * The Alertmanagers that Grafana sends Grafana-managed alerts to, that the user can read notifications in. The
 * built-in Grafana Alertmanager comes first, then the external Alertmanagers sorted by name. The org Alertmanager
 * choice selects between them. While the choice loads, both are included.
 *
 * The loading state and the error apply only when external Alertmanagers can be in the result. While loading, the
 * result has no items. On error, the result has no external Alertmanagers. It has the built-in Alertmanager only when
 * the user can read it and the choice is not `External`.
 */
export function useDataSourcesForNotifications(): DataSourcesForNotificationsResult {
  const builtInAccess = hasBuiltInAlertmanagerReadAccess();
  const externalAccess = hasAnyPermission([notificationsPermissions.read.external]);

  const { currentData: amConfigStatus } = alertmanagerApi.endpoints.getGrafanaAlertingConfigurationStatus.useQuery();
  const alertmanagersChoice = amConfigStatus?.alertmanagersChoice;

  const { items: externals, isLoading, error } = useAlertmanagerDataSources();

  const externalsApply = sendsToExternal({ builtInAccess, externalAccess, alertmanagersChoice });

  const items = useMemo(
    () => narrowToDataSourcesForNotifications(externals, { builtInAccess, externalAccess, alertmanagersChoice }),
    [externals, builtInAccess, externalAccess, alertmanagersChoice]
  );

  if (!externalsApply) {
    return { items, isLoading: false };
  }
  if (isLoading) {
    return { items: noAlertmanagers, isLoading: true };
  }
  return { items, isLoading: false, error };
}
