import { useBooleanFlagValue } from '@openfeature/react-sdk';
import {
  createContext,
  type Dispatch,
  type ReactNode,
  type SetStateAction,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
} from 'react';
import { usePrevious } from 'react-use';
import { type ListOnItemsRenderedProps } from 'react-window';

import { createAssistantContextItem, type OpenAssistantProps, useAssistant } from '@grafana/assistant';
import {
  CoreApp,
  type DataFrame,
  type LogLevel,
  type LogRowModel,
  LogsDedupStrategy,
  type LogsMetaItem,
  LogsSortOrder,
  shallowCompare,
  store,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { reportInteraction, getDataSourceInstance } from '@grafana/runtime';
import { useFlagAdaptivelogsEnableTimeMachine } from '@grafana/runtime/internal';
import { type PopoverContent } from '@grafana/ui';

import {
  checkLogsError,
  checkLogsFromTimeMachine,
  checkLogsSampled,
  downloadLogs as download,
  type DownloadFormat,
} from '../../utils';
import { getFieldSelectorState } from '../fieldSelector/fieldSelectorUtils';
import { getDisplayedFieldsForLogs } from '../otel/formats';

import { getDefaultDetailsMode, getDetailsWidth } from './LogDetailsContext';
import { type LogLineTimestampResolution } from './LogLine';
import { type GetRowContextQueryFn, type LogLineMenuCustomItem } from './LogLineMenu';
import { type LogListOptions, type LogListFontSize } from './LogList';
import { collectInsights } from './analytics';
import { logsSupportHighlighting } from './grammar';
import { logHasErrorAttributes, type LogListModel } from './processing';

export interface LogListContextData extends Omit<
  Props,
  'containerElement' | 'logs' | 'logsMeta' | 'showControls' | 'showLevel' | 'unwrappedColumns'
> {
  controlsExpanded: boolean;
  downloadLogs: (format: DownloadFormat) => void;
  filterLevels: LogLevel[];
  forceEscape: boolean;
  hasLogsFromTimeMachine?: boolean;
  hasLogsWithErrorAttributes?: boolean;
  hasLogsWithErrors?: boolean;
  hasSampledLogs?: boolean;
  hasUnescapedContent: boolean;
  logLineMenuCustomItems?: LogLineMenuCustomItem[];
  setControlsExpanded: (expanded: boolean) => void;
  setDedupStrategy: (dedupStrategy: LogsDedupStrategy) => void;
  setFilterLevels: (filterLevels: LogLevel[]) => void;
  setFontSize: (size: LogListFontSize) => void;
  setForceEscape: (forceEscape: boolean) => void;
  setLogListState: Dispatch<SetStateAction<LogListState>>;
  setPinnedLogs: (pinnedlogs: string[]) => void;
  setPrettifyJSON: (prettifyJSON: boolean) => void;
  setSyntaxHighlighting: (syntaxHighlighting: boolean) => void;
  setShowLevel: (showLevel: boolean) => void;
  setShowTime: (showTime: boolean) => void;
  setShowUniqueLabels: (showUniqueLabels: boolean) => void;
  setSortOrder: (sortOrder: LogsSortOrder) => void;
  setTimestampResolution: (format: LogLineTimestampResolution) => void;
  setUnwrappedColumns: (unwrappedColumns: boolean) => void;
  setWrapLogMessage: (showTime: boolean) => void;
  showLevel: boolean;
  timestampResolution: LogLineTimestampResolution;
  isAssistantAvailable: boolean;
  openAssistantByLog: ((log: LogListModel) => void) | undefined;
  unwrappedColumns: boolean;
  // Big log payloads can freeze or OOM the browser when highlighted. In those
  // situations highlighting is unavailable to protect the user experience.
  syntaxHighlightingUnavailable: boolean;
}

export const LogListContext = createContext<LogListContextData>({
  app: CoreApp.Unknown,
  allowDownload: true,
  controlsExpanded: false,
  dedupStrategy: LogsDedupStrategy.none,
  displayedFields: [],
  downloadLogs: () => {},
  filterLevels: [],
  forceEscape: false,
  fontSize: 'default',
  hasUnescapedContent: false,
  noInteractions: false,
  setControlsExpanded: () => {},
  setDedupStrategy: () => {},
  setFilterLevels: () => {},
  setFontSize: () => {},
  setForceEscape: () => {},
  setLogListState: () => {},
  setPinnedLogs: () => {},
  setPrettifyJSON: () => {},
  setShowLevel: () => {},
  setShowTime: () => {},
  setShowUniqueLabels: () => {},
  setSortOrder: () => {},
  setSyntaxHighlighting: () => {},
  setTimestampResolution: () => {},
  setUnwrappedColumns: () => {},
  setWrapLogMessage: () => {},
  showLevel: true,
  showTime: true,
  sortOrder: LogsSortOrder.Ascending,
  syntaxHighlighting: true,
  syntaxHighlightingUnavailable: false,
  timestampResolution: 'ns',
  wrapLogMessage: false,
  isAssistantAvailable: false,
  openAssistantByLog: () => {},
  unwrappedColumns: false,
});

export const useLogListContextData = (key: keyof LogListContextData) => {
  const data: LogListContextData = useContext(LogListContext);
  return data[key];
};

export const useLogListContext = (): LogListContextData => {
  return useContext(LogListContext);
};

export const useLogIsPinned = (log: LogListModel) => {
  const { pinnedLogs } = useContext(LogListContext);
  return pinnedLogs?.some((logId) => logId === log.rowId);
};

export const useLogIsPermalinked = (log: LogListModel) => {
  const { permalinkedLogId } = useContext(LogListContext);
  return permalinkedLogId && permalinkedLogId === log.uid;
};

export type LogListState = Pick<
  LogListContextData,
  | 'dedupStrategy'
  | 'fontSize'
  | 'forceEscape'
  | 'filterLevels'
  | 'pinnedLogs'
  | 'showUniqueLabels'
  | 'showTime'
  | 'sortOrder'
  | 'syntaxHighlighting'
  | 'timestampResolution'
>;

/** Undefined range means nothing real is currently visible (e.g. filtered to zero). */
export type OnRenderedLogsChanged = (range: ListOnItemsRenderedProps | undefined, logs: LogListModel[]) => void;

export interface Props {
  app: CoreApp;
  allowDownload?: boolean;
  children?: ReactNode;
  // Optional. Table-only consumers omit this; LogList passes its scroll container.
  containerElement?: HTMLDivElement;
  dedupStrategy: LogsDedupStrategy;
  displayedFields: string[];
  /** Tracks the contributions from `includeAdditionalLogs` since the last Loki query refresh or `loadMore` */
  includedAdditionalLogsCount?: number;
  filterLevels?: LogLevel[];
  fontSize: LogListFontSize;
  getRowContextQuery?: GetRowContextQueryFn;
  isCustomGrammar?: boolean;
  isLabelFilterActive?: (key: string, value: string, refId?: string) => Promise<boolean>;
  logs: LogRowModel[];
  logLineMenuCustomItems?: LogLineMenuCustomItem[];
  logsMeta?: LogsMetaItem[];
  logOptionsStorageKey?: string;
  logSupportsContext?: (row: LogRowModel) => boolean;
  noInteractions?: boolean;
  onClickFilterLabel?: (key: string, value: string, frame?: DataFrame) => void;
  onClickFilterOutLabel?: (key: string, value: string, frame?: DataFrame) => void;
  onClickFilterString?: (value: string, refId?: string) => void;
  onClickFilterOutString?: (value: string, refId?: string) => void;
  onClickShowField?: (key: string) => void;
  onClickHideField?: (key: string) => void;
  onLogOptionsChange?: (option: LogListOptions, value: string | boolean | string[]) => void;
  onLogLineHover?: (row?: LogRowModel) => void;
  onPermalinkClick?: (row: LogRowModel) => Promise<void>;
  onPinLine?: (row: LogRowModel) => void;
  onRenderedLogsChanged?: OnRenderedLogsChanged;
  onOpenContext?: (row: LogRowModel, onClose: () => void) => void;
  onUnpinLine?: (row: LogRowModel) => void;
  permalinkedLogId?: string;
  pinLineButtonTooltipTitle?: PopoverContent;
  pinnedLogs?: string[];
  prettifyJSON?: boolean;
  setDisplayedFields?: (displayedFields: string[]) => void;
  showControls: boolean;
  showLevel?: boolean;
  showLogAttributes?: boolean;
  showUniqueLabels?: boolean;
  showTime: boolean;
  sortOrder: LogsSortOrder;
  syntaxHighlighting?: boolean;
  timestampResolution?: LogLineTimestampResolution;
  unwrappedColumns?: boolean;
  wrapLogMessage: boolean;
}

export const LogListContextProvider = ({
  app,
  allowDownload,
  children,
  containerElement,
  logOptionsStorageKey,
  dedupStrategy,
  displayedFields,
  includedAdditionalLogsCount,
  filterLevels,
  fontSize,
  isCustomGrammar,
  isLabelFilterActive,
  getRowContextQuery,
  logs,
  logLineMenuCustomItems,
  logsMeta,
  logSupportsContext,
  noInteractions,
  onClickFilterLabel,
  onClickFilterOutLabel,
  onClickFilterString,
  onClickFilterOutString,
  onClickShowField,
  onClickHideField,
  onLogOptionsChange,
  onLogLineHover,
  onPermalinkClick,
  onPinLine,
  onRenderedLogsChanged,
  onOpenContext,
  onUnpinLine,
  permalinkedLogId,
  pinLineButtonTooltipTitle,
  pinnedLogs,
  prettifyJSON: prettifyJSONProp,
  setDisplayedFields,
  showControls,
  showLevel: showLevelProp = logOptionsStorageKey ? store.getBool(`${logOptionsStorageKey}.showLevel`, true) : true,
  showLogAttributes,
  showTime,
  showUniqueLabels,
  sortOrder,
  syntaxHighlighting,
  timestampResolution = logOptionsStorageKey
    ? (store.get(`${logOptionsStorageKey}.timestampResolution`) ?? 'ms')
    : 'ms',
  unwrappedColumns: unwrappedColumnsProp = false,
  wrapLogMessage: wrapLogMessageProp,
}: Props) => {
  const [logListState, setLogListState] = useState<LogListState>({
    dedupStrategy,
    filterLevels:
      filterLevels ?? (logOptionsStorageKey ? store.getObject(`${logOptionsStorageKey}.filterLevels`, []) : []),
    fontSize,
    forceEscape: logOptionsStorageKey ? store.getBool(`${logOptionsStorageKey}.forceEscape`, false) : false,
    pinnedLogs,
    showTime,
    showUniqueLabels,
    sortOrder,
    syntaxHighlighting,
    timestampResolution,
  });
  const { isAvailable: isAssistantAvailable, openAssistant } = useAssistant();
  const [prettifyJSON, setPrettifyJSONState] = useState(prettifyJSONProp);
  const [wrapLogMessage, setWrapLogMessageState] = useState(wrapLogMessageProp);
  const [unwrappedColumns, setUnwrappedColumnsState] = useState(unwrappedColumnsProp);
  const [showLevel, setShowLevelState] = useState(showLevelProp);
  const otelLogsFormattingEnabled = useBooleanFlagValue('otelLogsFormatting', false);
  const timeMachineLogsEnabled = useFlagAdaptivelogsEnableTimeMachine();

  useEffect(() => {
    if (noInteractions) {
      return;
    }
    collectInsights(logs, app, {
      dedupStrategy,
      fontSize,
      forceEscape: logListState.forceEscape,
      fieldSelectorOpen: getFieldSelectorState(logOptionsStorageKey),
      showTime,
      showUniqueLabels,
      syntaxHighlighting,
      wrapLogMessage,
      prettifyJSON,
      detailsWidth: getDetailsWidth(containerElement, logOptionsStorageKey),
      detailsMode: logOptionsStorageKey
        ? (store.get(`${logOptionsStorageKey}.detailsMode`) ?? getDefaultDetailsMode(containerElement))
        : getDefaultDetailsMode(containerElement),
      withDisplayedFields: displayedFields.length > 0,
      timestampResolution: logListState.timestampResolution,
    });
    // Just once
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const otelDisplayedFields = useMemo(() => {
    if (!otelLogsFormattingEnabled || !setDisplayedFields || showLogAttributes === false) {
      return [];
    }
    return getDisplayedFieldsForLogs(logs);
  }, [logs, otelLogsFormattingEnabled, setDisplayedFields, showLogAttributes]);

  // OTel displayed fields
  useEffect(() => {
    if (otelLogsFormattingEnabled && showLogAttributes !== false) {
      onLogOptionsChange?.('defaultDisplayedFields', otelDisplayedFields);
    }
  }, [onLogOptionsChange, otelDisplayedFields, otelLogsFormattingEnabled, showLogAttributes]);

  useEffect(() => {
    if (displayedFields.length > 0 || !setDisplayedFields) {
      return;
    }
    if (otelDisplayedFields.length) {
      setDisplayedFields(otelDisplayedFields);
    }
  }, [displayedFields.length, otelDisplayedFields, setDisplayedFields]);

  // Sync state
  useEffect(() => {
    // Props are updated in the context only of the panel is being externally controlled.
    if (showControls && app !== CoreApp.PanelEditor) {
      return;
    }
    const newState = {
      ...logListState,
      dedupStrategy,
      showTime,
      showUniqueLabels,
      sortOrder,
      syntaxHighlighting,
    };
    if (!shallowCompare(logListState, newState)) {
      setLogListState(newState);
    }
  }, [app, dedupStrategy, logListState, showControls, showTime, showUniqueLabels, sortOrder, syntaxHighlighting]);

  // Sync filter levels
  useEffect(() => {
    if (filterLevels === undefined) {
      return;
    }
    setLogListState((logListState) => {
      if (!shallowCompare(logListState.filterLevels, filterLevels)) {
        return { ...logListState, filterLevels };
      }
      return logListState;
    });
  }, [filterLevels]);

  // Sync font size
  useEffect(() => {
    setLogListState((logListState) => ({ ...logListState, fontSize }));
  }, [fontSize]);

  // Sync pinned logs
  useEffect(() => {
    if (!shallowCompare(logListState.pinnedLogs ?? [], pinnedLogs ?? [])) {
      setLogListState({ ...logListState, pinnedLogs });
    }
  }, [logListState, pinnedLogs]);

  // Sync prettifyJSON
  useEffect(() => {
    if (prettifyJSONProp !== undefined) {
      setPrettifyJSONState(prettifyJSONProp);
    }
  }, [prettifyJSONProp]);

  // Sync unwrappedColumns
  useEffect(() => {
    setUnwrappedColumnsState(unwrappedColumnsProp);
  }, [unwrappedColumnsProp]);

  // Sync wrapLogMessage
  useEffect(() => {
    setWrapLogMessageState(wrapLogMessageProp);
  }, [wrapLogMessageProp]);

  // Sync showLevel
  useEffect(() => {
    setShowLevelState(showLevelProp);
  }, [showLevelProp]);

  // Sync timestamp resolution
  useEffect(() => {
    setLogListState((state) => ({
      ...state,
      timestampResolution,
    }));
  }, [timestampResolution]);

  // Sync showLogAttributes
  const prevShowLogAttributes = usePrevious(showLogAttributes);
  useEffect(() => {
    if (prevShowLogAttributes === undefined) {
      return;
    }
    if (prevShowLogAttributes === true && showLogAttributes === false && setDisplayedFields) {
      setDisplayedFields([]);
    }
  }, [prevShowLogAttributes, setDisplayedFields, showLogAttributes]);

  const controlsExpandedFromStore = store.getBool(
    `${logOptionsStorageKey}.controlsExpanded`,
    getDefaultControlsExpandedMode(containerElement ?? null)
  );
  // If the user has a large viewport, show the expanded state by default
  const [controlsExpanded, setControlsExpanded] = useState<boolean>(controlsExpandedFromStore);

  const setDedupStrategy = useCallback(
    (dedupStrategy: LogsDedupStrategy) => {
      setLogListState({ ...logListState, dedupStrategy });
      onLogOptionsChange?.('dedupStrategy', dedupStrategy);
    },
    [logListState, onLogOptionsChange]
  );

  const setFontSize = useCallback(
    (fontSize: LogListFontSize) => {
      if (logOptionsStorageKey) {
        store.set(`${logOptionsStorageKey}.fontSize`, fontSize);
      }
      setLogListState((logListState) => ({ ...logListState, fontSize }));
      onLogOptionsChange?.('fontSize', fontSize);
    },
    [logOptionsStorageKey, onLogOptionsChange]
  );

  const setForceEscape = useCallback(
    (forceEscape: boolean) => {
      setLogListState({ ...logListState, forceEscape });
    },
    [logListState]
  );

  const setFilterLevels = useCallback(
    (filterLevels: LogLevel[]) => {
      setLogListState({ ...logListState, filterLevels });
      onLogOptionsChange?.('filterLevels', filterLevels);
    },
    [logListState, onLogOptionsChange]
  );

  const setPinnedLogs = useCallback(
    (pinnedLogs: string[]) => {
      setLogListState({ ...logListState, pinnedLogs });
      onLogOptionsChange?.('pinnedLogs', pinnedLogs);
    },
    [logListState, onLogOptionsChange]
  );

  const setShowLevel = useCallback(
    (newShowLevel: boolean) => {
      setShowLevelState(newShowLevel);
      if (logOptionsStorageKey) {
        store.set(`${logOptionsStorageKey}.showLevel`, newShowLevel);
      }
    },
    [logOptionsStorageKey]
  );

  const setShowTime = useCallback(
    (showTime: boolean) => {
      const newTimestampFormat = showTime === false ? 'ms' : logListState.timestampResolution;
      setLogListState({
        ...logListState,
        showTime,
        timestampResolution: newTimestampFormat,
      });
      onLogOptionsChange?.('showTime', showTime);
      if (logOptionsStorageKey) {
        store.set(`${logOptionsStorageKey}.showTime`, showTime);
        store.set(`${logOptionsStorageKey}.timestampResolution`, newTimestampFormat);
      }
    },
    [logListState, logOptionsStorageKey, onLogOptionsChange]
  );

  const setShowUniqueLabels = useCallback(
    (showUniqueLabels: boolean) => {
      setLogListState({ ...logListState, showUniqueLabels });
      onLogOptionsChange?.('showUniqueLabels', showUniqueLabels);
      if (logOptionsStorageKey) {
        store.set(`${logOptionsStorageKey}.showLabels`, showUniqueLabels);
      }
    },
    [logListState, logOptionsStorageKey, onLogOptionsChange]
  );

  const setPrettifyJSON = useCallback(
    (prettifyJSON: boolean) => {
      setPrettifyJSONState(prettifyJSON);
      if (logOptionsStorageKey) {
        store.set(`${logOptionsStorageKey}.prettifyLogMessage`, prettifyJSON);
      }
      onLogOptionsChange?.('prettifyLogMessage', prettifyJSON);
    },
    [logOptionsStorageKey, onLogOptionsChange]
  );

  const setSyntaxHighlighting = useCallback(
    (syntaxHighlighting: boolean) => {
      setLogListState({ ...logListState, syntaxHighlighting });
      onLogOptionsChange?.('syntaxHighlighting', syntaxHighlighting);
      if (logOptionsStorageKey) {
        store.set(`${logOptionsStorageKey}.syntaxHighlighting`, syntaxHighlighting);
      }
    },
    [logListState, logOptionsStorageKey, onLogOptionsChange]
  );

  const setSortOrder = useCallback(
    (sortOrder: LogsSortOrder) => {
      setLogListState({ ...logListState, sortOrder });
      onLogOptionsChange?.('sortOrder', sortOrder);
      if (logOptionsStorageKey) {
        store.set(`${logOptionsStorageKey}.sortOrder`, sortOrder);
      }
    },
    [logListState, logOptionsStorageKey, onLogOptionsChange]
  );

  const setUnwrappedColumns = useCallback(
    (unwrappedColumns: boolean) => {
      setUnwrappedColumnsState(unwrappedColumns);
      if (logOptionsStorageKey) {
        store.set(`${logOptionsStorageKey}.unwrappedColumns`, unwrappedColumns);
      }
    },
    [logOptionsStorageKey]
  );

  const setWrapLogMessage = useCallback(
    (wrapLogMessage: boolean) => {
      setWrapLogMessageState(wrapLogMessage);
      if (logOptionsStorageKey) {
        store.set(`${logOptionsStorageKey}.wrapLogMessage`, wrapLogMessage);
      }
      onLogOptionsChange?.('wrapLogMessage', wrapLogMessage);
    },
    [logOptionsStorageKey, onLogOptionsChange]
  );

  const downloadLogs = useCallback(
    (format: DownloadFormat) => {
      const filteredLogs =
        logListState.filterLevels.length === 0
          ? logs
          : logs.filter((log) => logListState.filterLevels.includes(log.logLevel));
      download(format, filteredLogs, logsMeta, displayedFields);
    },
    [displayedFields, logListState.filterLevels, logs, logsMeta]
  );

  const setTimestampResolution = useCallback(
    (timestampResolution: LogLineTimestampResolution) => {
      if (logOptionsStorageKey) {
        store.set(`${logOptionsStorageKey}.timestampResolution`, timestampResolution);
      }
      setLogListState((state) => ({
        ...state,
        timestampResolution,
      }));
    },
    [logOptionsStorageKey]
  );

  const openAssistantByLog = useCallback(
    (log: LogListModel) => {
      if (!openAssistant) {
        return;
      }
      handleOpenAssistant(openAssistant, log);
    },
    [openAssistant]
  );

  const hasLogsFromTimeMachine = useMemo(
    () => timeMachineLogsEnabled && logs.some((log) => !!checkLogsFromTimeMachine(log)),
    [logs, timeMachineLogsEnabled]
  );
  const hasLogsWithErrorAttributes = useMemo(() => logs.some(logHasErrorAttributes), [logs]);
  const hasLogsWithErrors = useMemo(() => logs.some((log) => !!checkLogsError(log)), [logs]);
  const hasSampledLogs = useMemo(() => logs.some((log) => !!checkLogsSampled(log)), [logs]);
  const hasUnescapedContent = useMemo(() => logs.some((r) => r.hasUnescapedContent), [logs]);

  const onClickShowFieldWrapper = useCallback(
    (key: string) => {
      if (!onClickShowField) {
        return;
      }
      onClickShowField(key);
      reportInteraction('logs_log_list_context_show_field', {
        key,
      });
    },
    [onClickShowField]
  );

  const onClickHideFieldWrapper = useCallback(
    (key: string) => {
      if (!onClickHideField) {
        return;
      }
      onClickHideField(key);
      reportInteraction('logs_log_list_context_hide_field', {
        key,
      });
    },
    [onClickHideField]
  );

  const syntaxHighlightingUnavailable = useMemo(() => !logsSupportHighlighting(logs), [logs]);

  return (
    <LogListContext.Provider
      value={{
        app,
        allowDownload,
        controlsExpanded,
        dedupStrategy: logListState.dedupStrategy,
        displayedFields,
        downloadLogs,
        includedAdditionalLogsCount,
        filterLevels: logListState.filterLevels,
        fontSize: logListState.fontSize,
        forceEscape: logListState.forceEscape,
        hasLogsFromTimeMachine,
        hasLogsWithErrorAttributes,
        hasLogsWithErrors,
        hasSampledLogs,
        hasUnescapedContent,
        isCustomGrammar,
        isLabelFilterActive,
        getRowContextQuery,
        logSupportsContext,
        logLineMenuCustomItems,
        logOptionsStorageKey,
        noInteractions: noInteractions ?? false,
        onClickFilterLabel,
        onClickFilterOutLabel,
        onClickFilterString,
        onClickFilterOutString,
        onClickShowField: onClickShowField ? onClickShowFieldWrapper : undefined,
        onClickHideField: onClickHideField ? onClickHideFieldWrapper : undefined,
        onLogLineHover,
        onPermalinkClick,
        onPinLine,
        onRenderedLogsChanged,
        onOpenContext,
        onUnpinLine,
        permalinkedLogId,
        pinLineButtonTooltipTitle,
        pinnedLogs: logListState.pinnedLogs,
        prettifyJSON,
        setControlsExpanded,
        setDedupStrategy,
        setDisplayedFields,
        setFilterLevels,
        setFontSize,
        setForceEscape,
        setLogListState,
        setPinnedLogs,
        setPrettifyJSON,
        setShowLevel,
        setShowTime,
        setShowUniqueLabels,
        setSortOrder,
        setSyntaxHighlighting,
        setTimestampResolution,
        setUnwrappedColumns,
        setWrapLogMessage,
        showLevel: Boolean(showLevel),
        showTime: logListState.showTime,
        showUniqueLabels: logListState.showUniqueLabels,
        sortOrder: logListState.sortOrder,
        syntaxHighlighting: logListState.syntaxHighlighting && !syntaxHighlightingUnavailable,
        syntaxHighlightingUnavailable: syntaxHighlightingUnavailable,
        timestampResolution: logListState.timestampResolution,
        unwrappedColumns,
        wrapLogMessage,
        isAssistantAvailable,
        openAssistantByLog,
      }}
    >
      {children}
    </LogListContext.Provider>
  );
};

export function isLogsSortOrder(value: unknown): value is LogsSortOrder {
  return value === LogsSortOrder.Ascending || value === LogsSortOrder.Descending;
}

export function isDedupStrategy(value: unknown): value is LogsDedupStrategy {
  return (
    value === LogsDedupStrategy.exact ||
    value === LogsDedupStrategy.none ||
    value === LogsDedupStrategy.numbers ||
    value === LogsDedupStrategy.signature
  );
}

async function handleOpenAssistant(openAssistant: (props: OpenAssistantProps) => void, log: LogListModel) {
  const datasource = await getDataSourceInstance(log.datasourceUid);
  const context = [];
  if (datasource) {
    context.push(
      createAssistantContextItem('datasource', {
        datasourceUid: datasource.uid,
      })
    );
  }
  openAssistant({
    origin: 'grafana/explain-log-line',
    prompt: `${t('logs.log-line-menu.log-line-explainer', 'Explain log line in a concise way')}:

      \`\`\`
${log.entry.replaceAll('`', '\\`')}
      \`\`\`
      `,
    context: [
      ...context,
      createAssistantContextItem('structured', {
        title: t('logs.log-line-menu.log-line', 'Log line'),
        data: {
          labels: log.labels,
          value: log.entry,
          timestamp: log.timestamp,
        },
      }),
    ],
  });
}

export function getDefaultControlsExpandedMode(container: HTMLDivElement | null): boolean {
  const width = container?.clientWidth ?? window.innerWidth;
  return width >= 1920;
}
