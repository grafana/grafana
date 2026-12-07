import { AlertManagerImplementation } from '@grafana/alerting/internal';
import { Stack } from '@grafana/ui';
import { DATASOURCES_ROUTES } from 'app/features/datasources/constants';
import { AlertmanagerChoice } from 'app/plugins/datasource/alertmanager/types';

import { type ExternalAlertmanagerDataSourceWithStatus } from '../../hooks/useExternalAmSelector';
import { useVanillaPrometheusAlertmanagerNames } from '../../hooks/useVanillaPrometheusAlertmanagers';
import { useRouteProxyActive } from '../../plugin-proxy/withRouteProxy';
import { isAlertmanagerDataSourceInterestedInAlerts, isProvisionedDataSource } from '../../utils/datasource';
import { createRelativeUrl } from '../../utils/url';

import { AlertmanagerCard } from './AlertmanagerCard';
import { useSettings } from './SettingsContext';

interface Props {
  onEditConfiguration: (dataSourceName: string) => void;
}

export const ExternalAlertmanagers = ({ onEditConfiguration }: Props) => {
  const {
    externalAlertmanagerDataSourcesWithStatus,
    configuration,
    enableAlertmanager,
    disableAlertmanager,
    forwardingDisabled,
  } = useSettings();

  // Configuring an external Alertmanager belongs to the Prometheus Alerting plugin once it's
  // installed. Whether Grafana delivers its own alerts there is still ours, so enable/disable stays.
  const routeProxyActive = useRouteProxyActive();
  const { names: vanillaAlertmanagerNames, isTypeUnknown: isAlertmanagerTypeUnknown } =
    useVanillaPrometheusAlertmanagerNames();

  // determine if the alertmanger is receiving alerts
  // this is true if Grafana is configured to send to either "both" or "external" and the Alertmanager datasource _wants_ to receive alerts.
  const isReceivingGrafanaAlerts = (
    externalDataSourceAlertmanager: ExternalAlertmanagerDataSourceWithStatus
  ): boolean => {
    const sendingToExternal = [AlertmanagerChoice.All, AlertmanagerChoice.External].some(
      (choice) => configuration?.alertmanagersChoice === choice
    );
    const wantsAlertsReceived = isAlertmanagerDataSourceInterestedInAlerts(
      externalDataSourceAlertmanager.dataSourceSettings
    );

    return sendingToExternal && wantsAlertsReceived;
  };

  return (
    <Stack direction="column" gap={0}>
      {externalAlertmanagerDataSourcesWithStatus.map((alertmanager) => {
        const { uid, name, jsonData, url } = alertmanager.dataSourceSettings;
        const { status } = alertmanager;

        const isReceiving = isReceivingGrafanaAlerts(alertmanager);
        const isProvisioned = isProvisionedDataSource(alertmanager.dataSourceSettings);
        const isReadOnly = isAlertmanagerTypeUnknown || vanillaAlertmanagerNames.has(name);
        // typescript on next line is wrong, as DATASOURCES_ROUTES.Edit is a RelativeUrl type, and replacing :uid with uid makes still a RelativeUrl
        // @ts-ignore
        const detailHref = createRelativeUrl(DATASOURCES_ROUTES.Edit.replace(/:uid/gi, uid));

        const handleEditConfiguration = routeProxyActive ? undefined : () => onEditConfiguration(name);
        const handleEnable = forwardingDisabled ? undefined : () => enableAlertmanager(uid);
        const handleDisable = forwardingDisabled ? undefined : () => disableAlertmanager(uid);

        return (
          <AlertmanagerCard
            key={uid}
            name={name}
            href={detailHref}
            url={url}
            provisioned={isProvisioned}
            readOnly={isReadOnly}
            showStatus={!forwardingDisabled}
            implementation={jsonData.implementation ?? AlertManagerImplementation.mimir}
            receiving={isReceiving}
            status={status}
            onEditConfiguration={handleEditConfiguration}
            onDisable={handleDisable}
            onEnable={handleEnable}
          />
        );
      })}
    </Stack>
  );
};
