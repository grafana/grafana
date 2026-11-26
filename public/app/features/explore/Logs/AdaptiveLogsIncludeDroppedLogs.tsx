import { type Observable } from 'rxjs';

import { type DataFrame, type LoadingState, type LogRowModel, type TimeRange } from '@grafana/data';
import { usePluginComponent } from '@grafana/runtime';
import { useFlagAdaptivelogsEnableTimeMachine } from '@grafana/runtime/internal';
import { type LogsSortOrder, type DataQuery } from '@grafana/schema';
import { type LogListModel } from 'app/features/logs/components/panel/processing';

const INCLUDE_DROPPED_LOGS_COMPONENT_ID = 'grafana-adaptivelogs-app/include-dropped-logs/v1';

/**
 * Indicate which logs are currently visible on screen (so we can include more in that range)
 * If indices are undefined, they are not visible (successfully fetched empty or filtered to zero)
 */
export type RenderedLogsWindow = {
  startRowIndex: number | undefined;
  endRowIndex: number | undefined;
  logsSortOrder: LogsSortOrder;
  /** The (potentially filtered) array of logs the indices apply to */
  logs: LogListModel[];
};

/**
 * A callback for an external component to include additional logs into the view. Only the first emission of
 * `frames$` is used; unsubscribe to cancel.
 */
type IncludeAdditionalLogs = (frames$: Observable<DataFrame[]>) => Observable<IncludeAdditionalLogsResult>;

type IncludeAdditionalLogsResult =
  | { status: 'success'; addedUniqueLogs: number; totalUniqueLogs: number }
  | { status: 'cancelled' };

type Props = {
  includeAdditionalLogs?: IncludeAdditionalLogs;
  /** All unique fetched logs */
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
