import { t, Trans } from '@grafana/i18n';
import { Badge, Stack, Text, Tooltip } from '@grafana/ui';

import { stepName } from '../telemetry/stepName';

import { selectorText } from './selectorText';
import { type PanelState } from './usePanelSeries';

/**
 * Says the data came from a later step, or from a selector with a filter left out. Its tooltip lists the filters left
 * out, the selector that was sent and the steps tried. A panel whose first step found the data shows nothing.
 */
export function RelaxedBadge({ state }: { state: PanelState }) {
  const step = state.status === 'data' ? state.step : undefined;
  if (!step || (step.index === 0 && step.meta.dropped.length === 0)) {
    return null;
  }

  return (
    <Tooltip
      content={
        <Stack direction="column" gap={0.5}>
          {step.meta.dropped.length > 0 && (
            <Text variant="bodySmall">
              <Trans i18nKey="drilldown.panels.relaxed-dropped" values={{ filters: selectorText(step.meta.dropped) }}>
                Left out: {{ filters: selectorText(step.meta.dropped) }}
              </Trans>
            </Text>
          )}
          <Text variant="bodySmall">
            <Trans i18nKey="drilldown.panels.relaxed-kept" values={{ selector: step.selector }}>
              Sent: {{ selector: step.selector }}
            </Trans>
          </Text>
          <Text variant="bodySmall">
            <Trans i18nKey="drilldown.panels.relaxed-tried" values={{ steps: step.tried.map(stepName).join(', ') }}>
              Steps tried: {{ steps: step.tried.map(stepName).join(', ') }}
            </Trans>
          </Text>
        </Stack>
      }
    >
      <span>
        <Badge color="orange" text={t('drilldown.panels.relaxed', 'Relaxed query')} />
      </span>
    </Tooltip>
  );
}
