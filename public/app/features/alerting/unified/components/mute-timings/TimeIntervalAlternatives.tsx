import { Trans } from '@grafana/i18n';
import { Box, Text, TextLink } from '@grafana/ui';
import { MAINTENANCE_WINDOWS_APP_ID } from 'app/core/appPluginIds';

import { usePluginBridge } from '../../hooks/usePluginBridge';
import { createRelativeUrl } from '../../utils/url';

const NEW_SILENCE_URL = createRelativeUrl('/alerting/silence/new');
const NEW_MAINTENANCE_WINDOW_PATH = `/a/${MAINTENANCE_WINDOWS_APP_ID}/maintenance-windows/new`;

/**
 * Time intervals, silences and maintenance windows each keep alerts quiet in a different way. Names the
 * other two, as the new silence and maintenance window forms do. Maintenance windows is a Grafana Cloud
 * app, so it's named only where it's enabled.
 */
export function TimeIntervalAlternatives() {
  const { installed: hasMaintenanceWindows } = usePluginBridge(MAINTENANCE_WINDOWS_APP_ID);

  return (
    <Box marginBottom={2}>
      <Text element="p" color="secondary">
        {hasMaintenanceWindows ? (
          <Trans i18nKey="alerting.time-interval-alternatives.with-maintenance-windows">
            Need something else? A <TextLink href={NEW_SILENCE_URL}>silence</TextLink> mutes notifications for a set
            time, and a <TextLink href={NEW_MAINTENANCE_WINDOW_PATH}>maintenance window</TextLink> stops SLOs from
            burning error budget or sending alerts during planned work.
          </Trans>
        ) : (
          <Trans i18nKey="alerting.time-interval-alternatives.silence">
            Need something else? A <TextLink href={NEW_SILENCE_URL}>silence</TextLink> mutes notifications for a set
            time.
          </Trans>
        )}
      </Text>
    </Box>
  );
}
