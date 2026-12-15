import { useState } from 'react';

import { useFlagGrafanaDrilldownFrontDoor } from '@grafana/runtime/internal';
import { Stack } from '@grafana/ui';
import { NavLandingPage } from 'app/core/components/NavLandingPage/NavLandingPage';
import { Page } from 'app/core/components/Page/Page';

import { AskAssistantBar } from './assistant/AskAssistantBar';
import { renderDrilldownTitle } from './datasources/DataSourcesButton';
import { useDataSourceChoices } from './datasources/useDataSourceChoices';
import { FallbackRecommendations } from './fallback/FallbackRecommendations';
import { FallbackServices } from './fallback/FallbackServices';
import { useHomeGates } from './gates/useHomeGates';
import { type KgEntity } from './kg/kgTypes';
import { RecommendationsSection } from './recommendations/RecommendationsSection';
import { deriveRecommendations } from './recommendations/deriveRecommendations';
import { NO_SCOPE, type ScopeChoice } from './scope/scope';
import { ServicesSection } from './services/ServicesSection';
import { useServiceList } from './services/useServiceList';
import { SignalTiles } from './signals/SignalTiles';
import { useSignalTargets } from './telemetry/useSignalTargets';

const RECOMMENDATION_LIMIT = 3;
const WINDOW_MS = 60 * 60 * 1000;
const MINUTE_MS = 60 * 1000;
const NO_ENTITIES: readonly KgEntity[] = [];

/**
 * The Drilldown home page. The signal tiles show on every stack. Recommendations and the services show only when
 * the Knowledge Graph is ready to answer, and the page order is Recommendations, Start from a signal, Your
 * services. The question box and the Analyze buttons also need the Grafana Assistant.
 */
export function DrilldownHomePage() {
  const enabled = useFlagGrafanaDrilldownFrontDoor();

  // With the flag off the route shows the landing page it showed before, and the Assistant and Knowledge Graph
  // lookups below never run.
  return enabled ? <DrilldownFrontDoor /> : <NavLandingPage navId="drilldown" />;
}

function DrilldownFrontDoor() {
  const gates = useHomeGates();

  return (
    <Page navId="drilldown" renderTitle={(title) => renderDrilldownTitle(title, gates.status === 'ready')}>
      <Page.Contents>
        {gates.status === 'ready' ? (
          <KnowledgeGraphHome kgDatasourceUid={gates.kgDatasourceUid} />
        ) : gates.status === 'unavailable' ? (
          <FallbackHome />
        ) : (
          <SignalTiles />
        )}
      </Page.Contents>
    </Page>
  );
}

// One window for the whole page: the hour before it opened, rounded to the minute, so a render never moves it.
function usePageRange() {
  const [range] = useState(() => {
    const endMs = Math.floor(Date.now() / MINUTE_MS) * MINUTE_MS;
    return { startMs: endMs - WINDOW_MS, endMs };
  });
  return range;
}

/**
 * The page without a Knowledge Graph: the firing alerts that name a service, the signal tiles, and the services of the
 * data sources the user picks.
 */
function FallbackHome() {
  const range = usePageRange();

  return (
    <Stack direction="column" gap={4}>
      <FallbackRecommendations range={range} />
      <SignalTiles />
      <FallbackServices range={range} />
    </Stack>
  );
}

function KnowledgeGraphHome({ kgDatasourceUid }: { kgDatasourceUid: string }) {
  const range = usePageRange();

  const [scope, setScope] = useState<ScopeChoice>(NO_SCOPE);
  const { state: list, search, clearSearch, unpin } = useServiceList({ kgDatasourceUid, range, scope });
  const choices = useDataSourceChoices();
  const targets = useSignalTargets(
    kgDatasourceUid,
    list.status === 'ready' ? list.entities : NO_ENTITIES,
    choices,
    scope
  );

  return (
    <Stack direction="column" gap={4}>
      {list.status === 'ready' && (
        <Stack direction="column" gap={2}>
          <AskAssistantBar
            entities={list.entities}
            allEntities={list.allEntities}
            complete={list.complete}
            range={range}
          />
          <RecommendationsSection
            recommendations={deriveRecommendations(list.allEntities, RECOMMENDATION_LIMIT)}
            range={range}
          />
        </Stack>
      )}
      <SignalTiles />
      <ServicesSection
        list={list}
        targets={targets}
        range={range}
        onSearch={search}
        onClearSearch={clearSearch}
        onUnpin={unpin}
        scope={scope}
        onScopeChange={setScope}
      />
    </Stack>
  );
}

export default DrilldownHomePage;
