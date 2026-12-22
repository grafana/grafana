import { css, cx } from '@emotion/css';
import { pick } from 'lodash';
import { lazy, Suspense, useEffect, useMemo, useState } from 'react';
import { shallowEqual } from 'react-redux';

import { type DataSourceInstanceListItem, type RawTimeRange, type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { Trans, t } from '@grafana/i18n';
import { reportInteraction } from '@grafana/runtime';
import { useFlagGrafanaExploreVariables, useFlagGrafanaVisualDesignRefresh } from '@grafana/runtime/internal';
import {
  ConstantVariable,
  CustomVariable,
  SceneObjectStateChangedEvent,
  SceneVariableValueChangedEvent,
  useSceneObjectState,
  VariableValueSelectWrapper,
} from '@grafana/scenes';
import {
  defaultIntervals,
  PageToolbar,
  RefreshPicker,
  SetInterval,
  ToolbarButton,
  ButtonGroup,
  useStyles2,
} from '@grafana/ui';
import { contextSrv } from 'app/core/services/context_srv';
import { getNextAvailableId } from 'app/features/dashboard-scene/settings/variables/utils';
import { DataSourcePicker } from 'app/features/datasources/components/picker/DataSourcePicker';
import { CORRELATION_EDITOR_POST_CONFIRM_ACTION } from 'app/types/explore';
import { type StoreState, useDispatch, useSelector } from 'app/types/store';

import { updateFiscalYearStartMonthForSession, updateTimeZoneForSession } from '../profile/state/reducers';
import { getFiscalYearStartMonth, getTimeZone } from '../profile/state/selectors';

import { ExploreTimeControls } from './ExploreTimeControls';
import { LiveTailButton } from './LiveTailButton';
import { ShortLinkButtonMenu } from './ShortLinkButtonMenu';
import { ToolbarExtensionPoint } from './extensions/ToolbarExtensionPoint';
import { changeDatasource } from './state/datasource';
import { changeCorrelationHelperData } from './state/explorePane';
import {
  splitClose,
  splitOpen,
  maximizePaneAction,
  evenPaneResizeAction,
  changeCorrelationEditorDetails,
} from './state/main';
import { cancelQueries, runQueries, selectIsWaitingForData } from './state/query';
import { isLeftPaneSelector, isSplit, selectCorrelationDetails, selectPanesEntries } from './state/selectors';
import { syncTimes, changeRefreshInterval } from './state/time';
import {
  addExploreVariable,
  createExploreVariableSet,
  isSyncingExploreVariables,
  variablesUpdatedAction,
} from './state/variables';
import { hasPersistedVariableStateChanged } from './state/variablesSerialization';
import { LiveTailControls } from './useLiveTailControls';

// Lazy-loaded so dashboard variable editor modules are only pulled when the drawer is opened.
const ExploreVariableEditor = lazy(() =>
  import('./Variables/ExploreVariableEditor').then((m) => ({ default: m.ExploreVariableEditor }))
);

const getStyles = (theme: GrafanaTheme2, splitted: Boolean, visualRefreshEnabled: boolean) => ({
  rotateIcon: css({
    '> div > svg': {
      transform: 'rotate(180deg)',
    },
  }),
  toolbarButton: css({
    display: 'flex',
    justifyContent: 'center',
    marginRight: theme.spacing(0.5),
    width: splitted && theme.spacing(6),
  }),
  pageToolbar: css({
    background: theme.flags.visualDesignRefresh ? theme.colors.background.page : theme.colors.background.canvas,
    borderTopLeftRadius: theme.shape.radius.lg,
    borderTopRightRadius: theme.shape.radius.lg,
    padding: theme.spacing(2, 0),
  }),
  variablesBar: css({
    display: 'flex',
    flexWrap: 'wrap',
    alignItems: 'center',
    gap: theme.spacing(1),
    paddingBottom: theme.spacing(1),
  }),
});

interface Props {
  exploreId: string;
  onChangeTime: (range: RawTimeRange, changedByScanner?: boolean) => void;
  onContentOutlineToogle: () => void;
  isContentOutlineOpen: boolean;
}

export function ExploreToolbar({ exploreId, onChangeTime, onContentOutlineToogle, isContentOutlineOpen }: Props) {
  const visualRefreshEnabled = useFlagGrafanaVisualDesignRefresh();
  const exploreVariablesEnabled = useFlagGrafanaExploreVariables();
  const dispatch = useDispatch();
  const splitted = useSelector(isSplit);
  const styles = useStyles2(getStyles, splitted, visualRefreshEnabled);

  const timeZone = useSelector((state: StoreState) => getTimeZone(state.user));
  const fiscalYearStartMonth = useSelector((state: StoreState) => getFiscalYearStartMonth(state.user));
  const { refreshInterval, datasourceInstance, range, isLive, isPaused, syncedTimes } = useSelector(
    (state: StoreState) => ({
      ...pick(state.explore.panes[exploreId]!, 'refreshInterval', 'datasourceInstance', 'range', 'isLive', 'isPaused'),
      syncedTimes: state.explore.syncedTimes,
    }),
    shallowEqual
  );
  const loading = useSelector(selectIsWaitingForData(exploreId));
  const variableSet = useSelector((state: StoreState) => state.explore.panes[exploreId]?.variableSet);
  const [fallbackVariableSet] = useState(() => createExploreVariableSet());
  const { variables: allVariables } = useSceneObjectState(variableSet ?? fallbackVariableSet);
  const variables = useMemo(
    () => (exploreVariablesEnabled ? allVariables.filter((v) => !(v instanceof ConstantVariable)) : []),
    [exploreVariablesEnabled, allVariables]
  );

  useEffect(() => {
    if (!exploreVariablesEnabled || !variableSet) {
      return;
    }

    const deactivate = variableSet.activate();
    const valueSub = variableSet.subscribeToEvent(SceneVariableValueChangedEvent, () => {
      if (isSyncingExploreVariables(variableSet)) {
        return;
      }
      dispatch(variablesUpdatedAction({ exploreId }));
      dispatch(runQueries({ exploreId }));
    });
    const stateSub = variableSet.subscribeToEvent(SceneObjectStateChangedEvent, (event) => {
      if (isSyncingExploreVariables(variableSet)) {
        return;
      }
      const { changedObject, prevState, newState } = event.payload;
      if (changedObject === variableSet) {
        return;
      }
      if (hasPersistedVariableStateChanged(prevState, newState)) {
        // Definition edits update the current URL in place without pushing a history entry per keystroke.
        dispatch(variablesUpdatedAction({ exploreId, replaceHistory: true }));
      }
      if (
        changedObject instanceof CustomVariable &&
        changedObject.hasAllValue() &&
        'allValue' in prevState &&
        'allValue' in newState &&
        prevState.allValue !== newState.allValue
      ) {
        dispatch(runQueries({ exploreId }));
      }
    });

    return () => {
      valueSub.unsubscribe();
      stateSub.unsubscribe();
      deactivate();
    };
  }, [exploreVariablesEnabled, variableSet, dispatch, exploreId]);

  const [isVariableEditorOpen, setIsVariableEditorOpen] = useState(false);
  const [initialEditingVariable, setInitialEditingVariable] = useState<{ key?: string; draftName?: string }>({});

  const onAddVariable = () => {
    const existing = variableSet?.state.variables ?? [];
    const name = getNextAvailableId('custom', existing);
    const variable = new CustomVariable({ name, allowCustomValue: true });
    dispatch(addExploreVariable({ exploreId, variable }));
    setInitialEditingVariable({ key: variable.state.key, draftName: name });
    setIsVariableEditorOpen(true);
  };

  const onManageVariables = () => {
    setInitialEditingVariable({});
    setIsVariableEditorOpen(true);
  };
  const isLargerPane = useSelector((state: StoreState) => state.explore.largerExploreId === exploreId);
  const showSmallTimePicker = useSelector((state) => splitted || state.explore.panes[exploreId]!.containerWidth < 1210);
  const showSmallDataSourcePicker = useSelector(
    (state) => state.explore.panes[exploreId]!.containerWidth < (splitted ? 700 : 800)
  );

  const panes = useSelector(selectPanesEntries);
  const correlationDetails = useSelector(selectCorrelationDetails);
  const isCorrelationsEditorMode = correlationDetails?.editorMode || false;
  const isLeftPane = useSelector(isLeftPaneSelector(exploreId));

  const shouldRotateSplitIcon = useMemo(
    () => (isLeftPane && isLargerPane) || (!isLeftPane && !isLargerPane),
    [isLeftPane, isLargerPane]
  );

  const refreshPickerLabel = t('explore.toolbar.refresh-picker-run', 'Run query');
  const refreshPickerCancelLabel = t('explore.toolbar.refresh-picker-cancel', 'Cancel');
  const tooltipLabel = loading ? refreshPickerCancelLabel : refreshPickerLabel;

  const onChangeDatasource = async (dsSettings: DataSourceInstanceListItem) => {
    if (!isCorrelationsEditorMode) {
      dispatch(changeDatasource({ exploreId, datasource: dsSettings.uid, options: { importQueries: true } }));
    } else {
      if (correlationDetails?.correlationDirty || correlationDetails?.queryEditorDirty) {
        // prompt will handle datasource change if needed
        dispatch(
          changeCorrelationEditorDetails({
            isExiting: true,
            postConfirmAction: {
              exploreId: exploreId,
              action: CORRELATION_EDITOR_POST_CONFIRM_ACTION.CHANGE_DATASOURCE,
              changeDatasourceUid: dsSettings.uid,
              isActionLeft: isLeftPane,
            },
          })
        );
      } else {
        // if the left pane is changing, clear helper data for right pane
        if (isLeftPane) {
          panes.forEach((pane) => {
            dispatch(
              changeCorrelationHelperData({
                exploreId: pane[0],
                correlationEditorHelperData: undefined,
              })
            );
          });
        }

        dispatch(changeDatasource({ exploreId, datasource: dsSettings.uid, options: { importQueries: true } }));
      }
    }
  };

  const onRunQuery = (loading = false) => {
    if (loading) {
      return dispatch(cancelQueries(exploreId));
    } else {
      return dispatch(runQueries({ exploreId }));
    }
  };

  const onChangeTimeZone = (timezone: string) => dispatch(updateTimeZoneForSession(timezone));

  const onOpenSplitView = () => {
    dispatch(splitOpen());
    reportInteraction('grafana_explore_split_view_opened', { origin: 'menu' });
  };

  const onCloseSplitView = () => {
    if (isCorrelationsEditorMode) {
      if (correlationDetails?.correlationDirty || correlationDetails?.queryEditorDirty) {
        // if dirty, prompt
        dispatch(
          changeCorrelationEditorDetails({
            isExiting: true,
            postConfirmAction: {
              exploreId: exploreId,
              action: CORRELATION_EDITOR_POST_CONFIRM_ACTION.CLOSE_PANE,
              isActionLeft: isLeftPane,
            },
          })
        );
      } else {
        // otherwise, clear helper data and close
        panes.forEach((pane) => {
          dispatch(
            changeCorrelationHelperData({
              exploreId: pane[0],
              correlationEditorHelperData: undefined,
            })
          );
        });
        dispatch(splitClose(exploreId));
        reportInteraction('grafana_explore_split_view_closed');
      }
    } else {
      dispatch(splitClose(exploreId));
      reportInteraction('grafana_explore_split_view_closed');
    }
  };

  const onClickResize = () => {
    if (isLargerPane) {
      dispatch(evenPaneResizeAction());
    } else {
      dispatch(maximizePaneAction({ exploreId }));
    }
  };

  const onChangeTimeSync = () => {
    dispatch(syncTimes(exploreId));
  };

  const onChangeFiscalYearStartMonth = (fiscalyearStartMonth: number) =>
    dispatch(updateFiscalYearStartMonthForSession(fiscalyearStartMonth));

  const onChangeRefreshInterval = (refreshInterval: string) => {
    dispatch(changeRefreshInterval({ exploreId, refreshInterval }));
  };

  return (
    <div>
      {refreshInterval && <SetInterval func={onRunQuery} interval={refreshInterval} loading={loading} />}
      <PageToolbar
        aria-label={t('explore.toolbar.aria-label', 'Explore toolbar')}
        data-testid={selectors.pages.Explore.toolbar.bar}
        leftItems={[
          <ToolbarButton
            key="content-outline"
            variant="canvas"
            tooltip={t('explore.explore-toolbar.tooltip-content-outline', 'Content outline')}
            data-testid={selectors.pages.Explore.toolbar.contentOutline}
            icon="list-ui-alt"
            iconOnly={splitted}
            onClick={onContentOutlineToogle}
            aria-expanded={isContentOutlineOpen}
            aria-controls={isContentOutlineOpen ? `content-outline-container-${exploreId}` : undefined}
            className={styles.toolbarButton}
          >
            <Trans i18nKey="explore.explore-toolbar.outline">Outline</Trans>
          </ToolbarButton>,
          <DataSourcePicker
            key={`${exploreId}-ds-picker`}
            mixed={!isCorrelationsEditorMode}
            onChange={onChangeDatasource}
            current={datasourceInstance?.getRef()}
            hideTextValue={showSmallDataSourcePicker}
            width={showSmallDataSourcePicker ? 8 : undefined}
          />,
          <ToolbarExtensionPoint
            key="toolbar-extension-point"
            exploreId={exploreId}
            timeZone={timeZone}
            extensionsToShow="queryless"
          />,
          exploreVariablesEnabled &&
            (variables.length > 0 ? (
              <ToolbarButton key="manage-variables" icon="cog" variant="canvas" onClick={onManageVariables}>
                <Trans i18nKey="explore.toolbar.manage-variables">Manage variables</Trans>
              </ToolbarButton>
            ) : (
              <ToolbarButton key="add-variable" icon="plus" variant="canvas" onClick={onAddVariable}>
                <Trans i18nKey="explore.toolbar.add-variable">Add variable</Trans>
              </ToolbarButton>
            )),
        ].filter(Boolean)}
        forceShowLeftItems
        className={styles.pageToolbar}
      >
        {[
          !splitted ? (
            <ToolbarButton
              variant="canvas"
              key="split"
              data-testid={selectors.pages.Explore.toolbar.split}
              tooltip={t('explore.toolbar.split-tooltip', 'Split the pane')}
              onClick={onOpenSplitView}
              icon="columns"
              disabled={isLive}
            >
              <Trans i18nKey="explore.toolbar.split-title">Split</Trans>
            </ToolbarButton>
          ) : (
            <ButtonGroup key="split-controls">
              <ToolbarButton
                variant="canvas"
                tooltip={
                  isLargerPane
                    ? t('explore.toolbar.split-narrow', 'Narrow pane')
                    : t('explore.toolbar.split-widen', 'Widen pane')
                }
                onClick={onClickResize}
                icon={isLargerPane ? 'gf-movepane-left' : 'gf-movepane-right'}
                iconOnly={true}
                className={cx(shouldRotateSplitIcon && styles.rotateIcon)}
              />
              <ToolbarButton
                data-testid={selectors.pages.Explore.toolbar.closeSplit}
                tooltip={t('explore.toolbar.split-close-tooltip', 'Close split pane')}
                onClick={onCloseSplitView}
                icon="times"
                variant="canvas"
              >
                <Trans i18nKey="explore.toolbar.split-close"> Close </Trans>
              </ToolbarButton>
            </ButtonGroup>
          ),
          <ToolbarExtensionPoint
            key="toolbar-extension-point"
            exploreId={exploreId}
            timeZone={timeZone}
            extensionsToShow="basic"
          />,
          !isLive && (
            <ExploreTimeControls
              key="timeControls"
              exploreId={exploreId}
              range={range}
              timeZone={timeZone}
              fiscalYearStartMonth={fiscalYearStartMonth}
              onChangeTime={onChangeTime}
              splitted={splitted}
              syncedTimes={syncedTimes}
              onChangeTimeSync={onChangeTimeSync}
              hideText={showSmallTimePicker}
              onChangeTimeZone={onChangeTimeZone}
              onChangeFiscalYearStartMonth={onChangeFiscalYearStartMonth}
            />
          ),
          <RefreshPicker
            key="refreshPicker"
            onIntervalChanged={onChangeRefreshInterval}
            value={refreshInterval}
            isLoading={loading}
            text={showSmallTimePicker ? undefined : refreshPickerLabel}
            loadingText={showSmallTimePicker ? undefined : refreshPickerCancelLabel}
            tooltip={showSmallTimePicker ? tooltipLabel : undefined}
            intervals={contextSrv.getValidIntervals(defaultIntervals)}
            isLive={isLive}
            onRefresh={() => onRunQuery(loading)}
            noIntervalPicker={isLive}
            primary={true}
            width={showSmallTimePicker ? '35px' : undefined}
            data-testid={selectors.pages.Explore.toolbar.refreshPicker}
          />,
          (!splitted || !isLeftPane) && <ShortLinkButtonMenu key="share" hideText={showSmallTimePicker} />,
          datasourceInstance?.meta.streaming && (
            <LiveTailControls key="liveControls" exploreId={exploreId}>
              {(c) => {
                const controls = {
                  ...c,
                  start: () => {
                    reportInteraction('grafana_explore_logs_live_tailing_clicked', {
                      datasourceType: datasourceInstance?.type,
                    });
                    c.start();
                  },
                };
                return (
                  <LiveTailButton
                    splitted={splitted}
                    isLive={isLive}
                    isPaused={isPaused}
                    start={controls.start}
                    pause={controls.pause}
                    resume={controls.resume}
                    stop={controls.stop}
                  />
                );
              }}
            </LiveTailControls>
          ),
        ].filter(Boolean)}
      </PageToolbar>
      {variables.length > 0 && (
        <div
          className={styles.variablesBar}
          role="region"
          aria-label={t('explore.toolbar.variables-aria-label', 'Explore variables')}
        >
          {variables.map((variable) => (
            <VariableValueSelectWrapper key={variable.state.key} variable={variable} showAlways />
          ))}
        </div>
      )}
      {exploreVariablesEnabled && isVariableEditorOpen && variableSet && (
        <Suspense fallback={null}>
          <ExploreVariableEditor
            exploreId={exploreId}
            variableSet={variableSet}
            initialVariableKey={initialEditingVariable.key}
            initialDraftName={initialEditingVariable.draftName}
            onClose={() => {
              setIsVariableEditorOpen(false);
              setInitialEditingVariable({});
            }}
          />
        </Suspense>
      )}
    </div>
  );
}
