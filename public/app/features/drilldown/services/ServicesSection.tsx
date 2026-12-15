import { useState } from 'react';

import { t, Trans } from '@grafana/i18n';
import { Alert, Button, Icon, IconButton, Input, LoadingPlaceholder, Stack, Text } from '@grafana/ui';

import { type PanelRange } from '../panels/panelClient';
import { ScopeFilter } from '../scope/ScopeFilter';
import { hasScope, type ScopeChoice } from '../scope/scope';
import { type SignalTargetsState } from '../telemetry/useSignalTargets';

import { ServiceCard } from './ServiceCard';
import { type ServiceListState } from './useServiceList';

export interface ServicesSectionProps {
  list: ServiceListState;
  targets: SignalTargetsState;
  range: PanelRange;
  onSearch: (name: string) => void;
  onClearSearch: () => void;
  /** Forgets the pinned service. */
  onUnpin: () => void;
  /** The cluster and namespace the list is narrowed to. */
  scope: ScopeChoice;
  onScopeChange: (scope: ScopeChoice) => void;
}

/**
 * The services section: a search by exact name, and a card for each service the list chose. It says when the
 * Knowledge Graph returned only part of its services, because the most urgent service may then be missing.
 */
export function ServicesSection({
  list,
  targets,
  range,
  onSearch,
  onClearSearch,
  onUnpin,
  scope,
  onScopeChange,
}: ServicesSectionProps) {
  const [typed, setTyped] = useState('');
  const searchedName = list.status === 'ready' ? list.searchedName : undefined;

  const clear = () => {
    setTyped('');
    onClearSearch();
  };

  return (
    <section>
      <Stack direction="column" gap={2}>
        <Stack direction="row" alignItems="center" gap={2} wrap="wrap">
          <Text element="h2" variant="h3">
            <Trans i18nKey="drilldown.services.title">Your services</Trans>
          </Text>
          <Stack direction="row" alignItems="center" gap={1}>
            <Input
              prefix={<Icon name="search" />}
              value={typed}
              width={32}
              aria-label={t('drilldown.services.search-label', 'Search for a service by name')}
              placeholder={t('drilldown.services.search-placeholder', 'Search for a service by name')}
              onChange={(event) => setTyped(event.currentTarget.value)}
              onKeyDown={(event) => {
                if (event.key === 'Enter') {
                  onSearch(typed);
                }
              }}
            />
            <Button variant="secondary" onClick={() => onSearch(typed)}>
              <Trans i18nKey="drilldown.services.search">Search</Trans>
            </Button>
            {searchedName !== undefined && (
              <IconButton
                name="times"
                tooltip={t('drilldown.services.clear-search', 'Clear the search')}
                onClick={clear}
              />
            )}
          </Stack>
          {list.status === 'ready' && (
            <ScopeFilter entities={list.allEntities} scope={scope} onChange={onScopeChange} />
          )}
        </Stack>
        <Body list={list} targets={targets} range={range} onUnpin={onUnpin} scoped={hasScope(scope)} />
      </Stack>
    </section>
  );
}

function Body({
  list,
  targets,
  range,
  onUnpin,
  scoped,
}: Pick<ServicesSectionProps, 'list' | 'targets' | 'range' | 'onUnpin'> & { scoped: boolean }) {
  if (list.status === 'loading') {
    return <LoadingPlaceholder text={t('drilldown.services.loading', 'Loading services')} />;
  }

  if (list.status === 'error') {
    return (
      <Alert severity="error" title={t('drilldown.services.error-title', 'Could not load the services')}>
        {list.message}
      </Alert>
    );
  }

  const { entities, lastSearchedId, searchedName, capped, complete } = list;
  const noMatch = searchedName !== undefined && lastSearchedId === undefined;

  return (
    <Stack direction="column" gap={2}>
      {capped ? (
        <Alert
          severity="info"
          title={t('drilldown.services.capped', 'The Knowledge Graph search hit its result limit')}
        >
          <Trans i18nKey="drilldown.services.capped-detail">
            These are the most urgent of the services it returned, and a more urgent service may be missing.
          </Trans>
        </Alert>
      ) : (
        !complete && (
          <Alert
            severity="info"
            title={t('drilldown.services.partial', 'The search returned only some of the services')}
          >
            <Trans i18nKey="drilldown.services.partial-detail">
              These are the most urgent of the services it returned.
            </Trans>
          </Alert>
        )
      )}
      {noMatch && (
        <Text color="secondary">
          <Trans i18nKey="drilldown.services.no-match" values={{ name: searchedName }}>
            No service is named {{ name: searchedName }}. These are the most urgent services.
          </Trans>
        </Text>
      )}
      {entities.length === 0 && (
        <Text color="secondary">
          {scoped ? (
            <Trans i18nKey="drilldown.services.empty-scope">No service was found in this cluster and namespace.</Trans>
          ) : (
            <Trans i18nKey="drilldown.services.empty">The Knowledge Graph has no services to list yet.</Trans>
          )}
        </Text>
      )}
      {entities.map((entity) => {
        const serviceTargets = targets.status === 'ready' ? targets.targets.get(entity.id) : undefined;
        return serviceTargets ? (
          <ServiceCard
            key={entity.id}
            name={entity.name}
            scope={[entity.env, entity.site, entity.namespace].filter(Boolean).join(' · ')}
            targets={serviceTargets}
            range={range}
            lastSearched={entity.id === lastSearchedId}
            onUnpin={onUnpin}
          />
        ) : (
          <LoadingPlaceholder
            key={entity.id}
            text={t('drilldown.services.loading-service', 'Loading {{name}}', { name: entity.name })}
          />
        );
      })}
    </Stack>
  );
}
