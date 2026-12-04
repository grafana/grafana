import { Trans } from '@grafana/i18n';
import { useFlagAlertingNavigationV2 } from '@grafana/runtime/internal';
import { Text, TextLink } from '@grafana/ui';
import { MAINTENANCE_WINDOWS_APP_ID } from 'app/core/appPluginIds';

import { usePluginBridge } from '../../hooks/usePluginBridge';
import { getTimeIntervalParentUrl } from '../../utils/navigation';

const NEW_MAINTENANCE_WINDOW_PATH = `/a/${MAINTENANCE_WINDOWS_APP_ID}/maintenance-windows/new`;

/**
 * Silences, time intervals and maintenance windows each keep alerts quiet in a different way, and
 * each form used to describe only itself, so people planning maintenance stopped here and never
 * found the one that also pauses SLOs. Names the other two. Maintenance windows is a Grafana Cloud
 * app, so it's named only where it's enabled.
 */
export function SilenceAlternatives() {
  const { installed: hasMaintenanceWindows } = usePluginBridge(MAINTENANCE_WINDOWS_APP_ID);
  const timeIntervalsUrl = getTimeIntervalParentUrl(useFlagAlertingNavigationV2());

  return (
    <Text element="p" color="secondary">
      {hasMaintenanceWindows ? (
        <Trans i18nKey="alerting.silence-alternatives.with-maintenance-windows">
          Need something else? A <TextLink href={timeIntervalsUrl}>time interval</TextLink> mutes notifications on a
          schedule, and a <TextLink href={NEW_MAINTENANCE_WINDOW_PATH}>maintenance window</TextLink> stops SLOs from
          burning error budget or sending alerts during planned work.
        </Trans>
      ) : (
        <Trans i18nKey="alerting.silence-alternatives.time-interval">
          Need something else? A <TextLink href={timeIntervalsUrl}>time interval</TextLink> mutes notifications on a
          schedule.
        </Trans>
      )}
    </Text>
  );
}
