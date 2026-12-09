import { t, Trans } from '@grafana/i18n';
import { Badge, Button, Stack, Text } from '@grafana/ui';

import { type KgEntity } from '../kg/kgTypes';
import { ServicePanels } from '../panels/ServicePanels';
import { type PanelRange } from '../panels/panelClient';
import { usePanelSeries } from '../panels/usePanelSeries';
import { type ServiceTargets } from '../telemetry/useSignalTargets';

export interface ServiceCardProps {
  entity: KgEntity;
  targets: ServiceTargets;
  range: PanelRange;
  /** True for the service the user searched last, which stays on the list. */
  lastSearched?: boolean;
  /** Forgets the pinned service. The button shows only on the last searched service, which is the pinned one. */
  onUnpin?: () => void;
}

/**
 * One service: its name and the scope it was found in, above its traces, metrics, logs and profiles. Every service
 * uses this card. The scope is shown because the same name can exist in several environments, sites and namespaces.
 */
export function ServiceCard({ entity, targets, range, lastSearched = false, onUnpin }: ServiceCardProps) {
  const states = usePanelSeries(targets, range);
  const scope = [entity.env, entity.site, entity.namespace].filter(Boolean).join(' · ');

  return (
    <section aria-label={entity.name}>
      <Stack direction="column" gap={2}>
        <Stack direction="row" alignItems="center" gap={1} wrap="wrap">
          <Text element="h3" variant="h4">
            {entity.name}
          </Text>
          {scope && <Text color="secondary">{scope}</Text>}
          {lastSearched && (
            <Badge color="blue" icon="gf-pin" text={t('drilldown.service.last-searched', 'Last searched')} />
          )}
          {lastSearched && onUnpin && (
            <Button
              size="sm"
              variant="secondary"
              fill="text"
              icon="times"
              aria-label={t('drilldown.service.unpin-label', 'Unpin {{name}}', { name: entity.name })}
              onClick={onUnpin}
            >
              <Trans i18nKey="drilldown.service.unpin">Unpin</Trans>
            </Button>
          )}
        </Stack>
        <ServicePanels targets={targets} states={states} />
      </Stack>
    </section>
  );
}
