import { css } from '@emotion/css';
import { useCallback, useMemo, useState } from 'react';

import { type DataFrame, DataLinksContext, type SplitOpen, type TimeRange } from '@grafana/data';
import { t } from '@grafana/i18n';
import { config, reportInteraction } from '@grafana/runtime';
import { PanelChrome, useStyles2 } from '@grafana/ui';
import { type StoreState, useSelector } from 'app/types/store';

import { useExploreDataLinkPostProcessor } from '../hooks/useExploreDataLinkPostProcessor';

import { TraceView } from './TraceView';
import { UnpruneDrawer } from './UnpruneDrawer';
import { type UnpruneTarget } from './components/utils/summary-span';
import { getPruneStatus } from './utils/prune-status';
import { transformDataFrames } from './utils/transform';

interface Props {
  dataFrames: DataFrame[];
  splitOpenFn: SplitOpen;
  exploreId: string;
  scrollElement?: Element;
  timeRange: TimeRange;
}

export function TraceViewContainer(props: Props) {
  // At this point we only show single trace
  const frame = props.dataFrames[0];
  const { dataFrames, splitOpenFn, exploreId, scrollElement, timeRange } = props;
  const traceProp = useMemo(() => transformDataFrames(frame), [frame]);
  const datasource = useSelector(
    (state: StoreState) => state.explore.panes[props.exploreId]?.datasourceInstance ?? undefined
  );
  const styles = useStyles2(getStyles);
  const dataLinkPostProcessor = useExploreDataLinkPostProcessor(splitOpenFn, timeRange);
  const [unpruneTarget, setUnpruneTarget] = useState<UnpruneTarget>();
  const datasourceType = datasource?.type;
  // A trace pruned before it reached Tempo only exists in pruned form, so querying again without
  // pruning would return the same summary spans.
  const canUnprune = datasourceType === 'tempo' && getPruneStatus(frame) !== 'PRUNED_ON_WRITE';

  const handleUnprune = useCallback(
    (target: UnpruneTarget) => {
      reportInteraction('grafana_traces_summary_span_unprune_clicked', {
        datasourceType,
        grafana_version: config.buildInfo.version,
      });
      setUnpruneTarget(target);
    },
    [datasourceType]
  );
  const handleCloseUnprune = useCallback(() => setUnpruneTarget(undefined), []);

  if (!traceProp) {
    return null;
  }

  return (
    <div className={styles.container}>
      <PanelChrome padding="none" title={t('explore.trace-view-container.title-trace', 'Trace')}>
        <DataLinksContext.Provider value={{ dataLinkPostProcessor }}>
          <TraceView
            exploreId={exploreId}
            dataFrames={dataFrames}
            splitOpenFn={splitOpenFn}
            scrollElement={scrollElement}
            traceProp={traceProp}
            datasource={datasource}
            timeRange={timeRange}
            onUnprune={canUnprune ? handleUnprune : undefined}
          />
          {unpruneTarget && datasource && (
            <UnpruneDrawer
              key={unpruneTarget.summarySpanId}
              traceId={traceProp.traceID}
              target={unpruneTarget}
              datasource={datasource}
              timeRange={timeRange}
              splitOpenFn={splitOpenFn}
              onClose={handleCloseUnprune}
            />
          )}
        </DataLinksContext.Provider>
      </PanelChrome>
    </div>
  );
}

const getStyles = () => {
  return {
    container: css({
      '& > section': {
        /* 
        The PanelChrome component sets the overflow property, which prevents the Trace View header from 
        being sticky by creating a new scrolling ancestor.
        This is a workaround to allow the header to be sticky.
        */
        overflow: 'initial',
      },
    }),
  };
};
