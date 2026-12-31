import { createAction } from '@reduxjs/toolkit';
import { type AnyAction } from 'redux';

import { type ScopedVars, type TimeRange } from '@grafana/data';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import {
  SafeSerializableSceneObject,
  SceneObjectBase,
  type SceneObjectState,
  SceneTimeRange,
  type SceneVariable,
  SceneVariableSet,
} from '@grafana/scenes';
import { type TimeZone } from '@grafana/schema';
import { type ExploreItemState } from 'app/types/explore';
import { type ThunkResult } from 'app/types/store';

export interface AddExploreVariableOptions {
  exploreId: string;
  variable: SceneVariable;
}

export interface RemoveExploreVariableOptions {
  exploreId: string;
  name: string;
}

export interface SetExploreVariablesOptions {
  exploreId: string;
  variables: SceneVariable[];
}

export interface VariablesUpdatedPayload {
  exploreId: string;
  /** When true, syncToURL updates the current URL with history.replace instead of pushing a new entry. */
  replaceHistory?: boolean;
}

export const variablesUpdatedAction = createAction<VariablesUpdatedPayload>('explore/variablesUpdated');

// Suppresses toolbar event listeners during programmatic URL/init sync by SceneVariableSet identity.
// Relies on CustomVariable validation inside SceneVariableSet.setState completing synchronously.
const syncingVariableSets = new WeakSet<SceneVariableSet>();

export function isExploreVariablesEnabled(): boolean {
  return getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaExploreVariables, false);
}

export function isSyncingExploreVariables(variableSet: SceneVariableSet): boolean {
  return syncingVariableSets.has(variableSet);
}

/**
 * Lightweight per-request SceneObject exposing a query's exact time range and the pane's
 * SceneVariableSet to sceneGraph.interpolate without re-parenting or mutating the set.
 */
class QueryRequestSceneScope extends SceneObjectBase<SceneObjectState> {
  private readonly _variableSet: SceneVariableSet;

  constructor(variableSet: SceneVariableSet, timeRange?: SceneTimeRange) {
    super(timeRange ? { $timeRange: timeRange } : {});
    this._variableSet = variableSet;
  }

  override get state(): SceneObjectState {
    return {
      ...super.state,
      $variables: this._variableSet,
    };
  }
}

export function createExploreVariableSet(variables: SceneVariable[] = []): SceneVariableSet {
  return new SceneVariableSet({ variables });
}

export function addExploreVariable({ exploreId, variable }: AddExploreVariableOptions): ThunkResult<void> {
  return (dispatch, getState) => {
    const variableSet = getState().explore.panes[exploreId]?.variableSet;
    if (!variableSet) {
      return;
    }
    variableSet.setState({ variables: [...variableSet.state.variables, variable] });
    dispatch(variablesUpdatedAction({ exploreId }));
  };
}

export function removeExploreVariable({ exploreId, name }: RemoveExploreVariableOptions): ThunkResult<void> {
  return (dispatch, getState) => {
    const variableSet = getState().explore.panes[exploreId]?.variableSet;
    if (!variableSet) {
      return;
    }
    const nextVariables = variableSet.state.variables.filter((v) => v.state.name !== name);
    if (nextVariables.length === variableSet.state.variables.length) {
      return;
    }
    variableSet.setState({ variables: nextVariables });
    dispatch(variablesUpdatedAction({ exploreId }));
  };
}

export function setExploreVariables({ exploreId, variables }: SetExploreVariablesOptions): ThunkResult<void> {
  return (dispatch, getState) => {
    const variableSet = getState().explore.panes[exploreId]?.variableSet;
    if (!variableSet) {
      return;
    }
    // Suppress toolbar event-driven runQueries during programmatic URL/init sync; callers run queries once.
    syncingVariableSets.add(variableSet);
    try {
      variableSet.setState({ variables });
    } finally {
      syncingVariableSets.delete(variableSet);
    }
    dispatch(variablesUpdatedAction({ exploreId, replaceHistory: true }));
  };
}

/**
 * Builds the ScopedVars passed into live Explore query runs (`runQueries` and `runLoadMoreLogsQueries`).
 * Pure and safe for concurrent requests with different time ranges.
 * Query history, query library, Add to dashboard, and data links intentionally keep raw `$var` text.
 */
export function buildExploreScopedVars(
  variableSet: SceneVariableSet | undefined,
  baseScopedVars: ScopedVars,
  range?: TimeRange,
  timeZone?: TimeZone
): ScopedVars {
  if (!isExploreVariablesEnabled() || !variableSet || variableSet.state.variables.length === 0) {
    return baseScopedVars;
  }

  const hasValidRange = Boolean(range?.from && range?.to);
  const timeRange = hasValidRange
    ? new SceneTimeRange({
        from: typeof range!.raw?.from === 'string' ? range!.raw.from : range!.from.toISOString(),
        to: typeof range!.raw?.to === 'string' ? range!.raw.to : range!.to.toISOString(),
        value: range,
        timeZone,
      })
    : undefined;

  const requestScope = new QueryRequestSceneScope(variableSet, timeRange);
  return {
    ...baseScopedVars,
    __sceneObject: new SafeSerializableSceneObject(requestScope),
  };
}

// Thunks update the pane's SceneVariableSet in place (Explore keeps non-serializable instances in state
// with serializableCheck/immutableCheck disabled in configureStore.ts); React components re-render via
// useSceneObjectState, while this action clears the query cache and notifies URL sync.
export const variablesReducer = (state: ExploreItemState, action: AnyAction): ExploreItemState => {
  if (variablesUpdatedAction.match(action)) {
    return { ...state, cache: [] };
  }

  return state;
};
