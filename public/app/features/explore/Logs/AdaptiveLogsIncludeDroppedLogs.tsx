import { type DataFrame, type LoadingState, type LogRowModel, type TimeRange } from '@grafana/data';
import { usePluginComponent } from '@grafana/runtime';
import { useFlagAdaptivelogsEnableTimeMachine } from '@grafana/runtime/internal';
import { type LogsSortOrder, type DataQuery } from '@grafana/schema';

const INCLUDE_DROPPED_LOGS_COMPONENT_ID = 'grafana-adaptivelogs-app/include-dropped-logs/v1';

/**
 * Indicate which logs are currently visible on screen (so we can include more in that range)
 */
type RenderedLogsWindow = {
  startRowIndex: number;
  endRowIndex: number;
  logsSortOrder: LogsSortOrder;
};

/**
 * A callback for an external component to include additional logs into the view.
 */
type IncludeAdditionalLogs = (frames: DataFrame[]) => Promise<IncludeAdditionalLogsResult>;

type IncludeAdditionalLogsResult = {
  addedUniqueLogs: number;
  totalUniqueLogs: number;
};

type Props = {
  includeAdditionalLogs?: IncludeAdditionalLogs;
  logs: LogRowModel[];
  logsLoadingState: LoadingState;
  queries?: DataQuery[];
  renderedLogsWindow?: RenderedLogsWindow;
  queryTimeRange?: TimeRange;
};

export function AdaptiveLogsIncludeDroppedLogs(props: Props) {
  const timeMachineEnabled = useFlagAdaptivelogsEnableTimeMachine();

  if (!timeMachineEnabled || !props.queries?.length) {
    return null;
  }

  return <IncludeDroppedLogsPluginComponent {...props} />;
}

// usePluginComponent() triggers plugin discovery/loading as a side effect, so it's kept out of
// the flag check above to avoid that cost for users without the feature flag enabled.
function IncludeDroppedLogsPluginComponent(props: Props) {
  const { component: IncludeDroppedLogs, isLoading } = usePluginComponent<Props>(INCLUDE_DROPPED_LOGS_COMPONENT_ID);

  if (isLoading || !IncludeDroppedLogs) {
    return null;
  }

  return <IncludeDroppedLogs {...props} />;
}
