import { isEqual, omit } from 'lodash';

import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { type SceneDataQuery, SceneObjectBase, type SceneObjectState, SceneQueryRunner } from '@grafana/scenes';
import {
  type ConditionalRenderingGroupSpec,
  type PanelQueryKind,
  type QueryConditionalRenderingGroupKind,
  type QueryConditionalRenderingGroupSpec,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';

import { ConditionalRenderingGroup } from './group/ConditionalRenderingGroup';

export interface QueryConditionalRenderingBehaviourState extends SceneObjectState {
  /** refIds of the gated queries, index-aligned with `groups` */
  refIds: string[];
  groups: ConditionalRenderingGroup[];
  /** refIds of the queries hidden by this behaviour rather than by the dashboard author */
  conditionallyHidden: string[];
}

/**
 * Hides the queries of its parent `SceneQueryRunner` whose conditional rendering group evaluates to hidden, so they
 * are not sent to the data source, and re-runs the panel when a group result changes.
 *
 * Queries hidden by a condition keep their authored `hide` value in the save model: serializers read it through
 * `getAuthoredHide`.
 */
export class QueryConditionalRenderingBehaviour extends SceneObjectBase<QueryConditionalRenderingBehaviourState> {
  /** Stops watching each active group, see `_watchGroup` */
  private _unwatchGroups = new Map<ConditionalRenderingGroup, () => void>();

  public constructor(state: Partial<QueryConditionalRenderingBehaviourState>) {
    super({ refIds: [], groups: [], conditionallyHidden: [], ...state });

    this.addActivationHandler(() => this._activationHandler());
  }

  /** Returns a behaviour for the queries that have a conditional rendering group, or undefined if none has one. */
  public static fromPanelQueries(queries: PanelQueryKind[]): QueryConditionalRenderingBehaviour | undefined {
    const refIds: string[] = [];
    const groups: ConditionalRenderingGroup[] = [];

    for (const query of queries) {
      if (query.spec.conditionalRendering) {
        refIds.push(query.spec.refId);
        groups.push(ConditionalRenderingGroup.deserialize(query.spec.conditionalRendering));
      }
    }

    return groups.length > 0 ? new QueryConditionalRenderingBehaviour({ refIds, groups }) : undefined;
  }

  public getGroup(refId: string): ConditionalRenderingGroup | undefined {
    const index = this.state.refIds.indexOf(refId);
    return index === -1 ? undefined : this.state.groups[index];
  }

  /** Returns the save model of the conditional rendering group of the query, or undefined if it has none. */
  public serializeGroup(refId: string): QueryConditionalRenderingGroupKind | undefined {
    const group = this.getGroup(refId)?.serialize();

    if (!group) {
      return undefined;
    }

    // Data conditions are not supported on queries: they never get a result here, and are dropped on save.
    return { kind: group.kind, spec: { ...group.spec, items: group.spec.items.filter(isQueryConditionItem) } };
  }

  /** Returns the `hide` value of the query as authored, ignoring a hide applied by its condition. */
  public getAuthoredHide(query: SceneDataQuery): boolean {
    return Boolean(query.hide) && !this.state.conditionallyHidden.includes(query.refId);
  }

  private _activationHandler(): () => void {
    const queryRunner = this.parent;

    if (!(queryRunner instanceof SceneQueryRunner)) {
      throw new Error('QueryConditionalRenderingBehaviour must be attached to a SceneQueryRunner');
    }

    for (const group of this.state.groups) {
      this._watchGroup(group, queryRunner);
    }

    // Queries replaced from outside (query editor, undo) get their conditions re-applied synchronously, so the run
    // triggered by whoever replaced them already uses the right `hide` flags.
    this._subs.add(
      queryRunner.subscribeToState((newState, prevState) => {
        if (newState.queries !== prevState.queries) {
          this._syncWithQueries(prevState.queries, newState.queries, queryRunner);
          this._applyConditions(queryRunner);
        }
      })
    );

    // The runner reads its queries once its data source is resolved, so a first run started by its own activation
    // picks up these changes. A runner that already has data does not re-run on activation and needs a nudge.
    if (this._applyConditions(queryRunner) && queryRunner.state.data) {
      queryRunner.runQueries();
    }

    return () => {
      this._unwatchGroups.forEach((unwatch) => unwatch());
      this._unwatchGroups.clear();
    };
  }

  /** Activates the group and re-applies the conditions, re-running the panel if needed, when its result changes. */
  private _watchGroup(group: ConditionalRenderingGroup, queryRunner: SceneQueryRunner): void {
    const deactivate = group.isActive ? undefined : group.activate();
    const subscription = group.subscribeToState((newState, prevState) => {
      if (newState.result !== prevState.result && this._applyConditions(queryRunner)) {
        queryRunner.runQueries();
      }
    });

    this._unwatchGroups.set(group, () => {
      subscription.unsubscribe();
      deactivate?.();
    });
  }

  /**
   * Updates the groups and the condition hides after a change of the query list:
   * - a query renamed in place (same position, new `refId`) keeps its group and condition hide under its new `refId`;
   * - a duplicate of a gated query (same content, new `refId`) gets a copy of its group and condition hide;
   * - the group and condition hide of a removed query are dropped, so a new query reusing its `refId` starts without a
   *   condition and with an authored `hide`.
   */
  private _syncWithQueries(
    previousQueries: SceneDataQuery[],
    queries: SceneDataQuery[],
    queryRunner: SceneQueryRunner
  ): void {
    const renames = findRenames(previousQueries, queries);
    const currentRefIds = new Set(queries.map((query) => query.refId));
    const refIds: string[] = [];
    const groups: ConditionalRenderingGroup[] = [];
    const conditionallyHidden: string[] = [];
    let changed = false;

    this.state.refIds.forEach((previousRefId, index) => {
      const group = this.state.groups[index];
      const refId = renames.get(previousRefId) ?? previousRefId;

      if (!currentRefIds.has(refId)) {
        this._unwatchGroups.get(group)?.();
        this._unwatchGroups.delete(group);
        changed = true;
        return;
      }

      changed ||= refId !== previousRefId;
      refIds.push(refId);
      groups.push(group);
      if (this.state.conditionallyHidden.includes(previousRefId)) {
        conditionallyHidden.push(refId);
      }
    });

    const previousRefIds = new Set(previousQueries.map((query) => query.refId));
    const renamedRefIds = new Set(renames.values());
    const copiedGroups: ConditionalRenderingGroup[] = [];

    for (const query of queries) {
      if (previousRefIds.has(query.refId) || renamedRefIds.has(query.refId)) {
        continue;
      }

      const original = previousQueries.find(
        (previous) => refIds.includes(previous.refId) && isEqual(omit(previous, 'refId'), omit(query, 'refId'))
      );

      if (!original) {
        continue;
      }

      const copy = ConditionalRenderingGroup.deserialize(groups[refIds.indexOf(original.refId)].serialize());
      refIds.push(query.refId);
      groups.push(copy);
      copiedGroups.push(copy);
      if (conditionallyHidden.includes(original.refId)) {
        conditionallyHidden.push(query.refId);
      }
      changed = true;
    }

    if (!changed) {
      return;
    }

    this.setState({ refIds, groups, conditionallyHidden });

    // Watched once in the state, so their conditions can look up variables through this behaviour.
    for (const group of copiedGroups) {
      this._watchGroup(group, queryRunner);
    }
  }

  /**
   * Sets the `hide` flag of each gated query to its authored value, or to true while its group evaluates to hidden;
   * returns whether any query changed.
   */
  private _applyConditions(queryRunner: SceneQueryRunner): boolean {
    if (!getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaDashboardsQueryConditionalRendering, false)) {
      return false;
    }

    const conditionallyHidden = new Set(this.state.conditionallyHidden);
    let queriesChanged = false;

    const queries = queryRunner.state.queries.map((query) => {
      const group = this.getGroup(query.refId);

      if (!group) {
        return query;
      }

      const authoredHide = Boolean(query.hide) && !conditionallyHidden.has(query.refId);
      const hide = authoredHide || !group.state.result;

      if (hide && !authoredHide) {
        conditionallyHidden.add(query.refId);
      } else {
        conditionallyHidden.delete(query.refId);
      }

      if (hide === Boolean(query.hide)) {
        return query;
      }

      queriesChanged = true;
      return { ...query, hide };
    });

    const previouslyHidden = this.state.conditionallyHidden;
    if (
      conditionallyHidden.size !== previouslyHidden.length ||
      previouslyHidden.some((refId) => !conditionallyHidden.has(refId))
    ) {
      this.setState({ conditionallyHidden: [...conditionallyHidden] });
    }

    if (queriesChanged) {
      queryRunner.setState({ queries });
    }

    return queriesChanged;
  }
}

/** Returns the `refId` renames between two query lists, mapping each previous `refId` to its new one. */
function findRenames(previousQueries: SceneDataQuery[], queries: SceneDataQuery[]): Map<string, string> {
  const renames = new Map<string, string>();

  if (previousQueries.length !== queries.length) {
    return renames;
  }

  const previousRefIds = new Set(previousQueries.map((query) => query.refId));
  const currentRefIds = new Set(queries.map((query) => query.refId));

  queries.forEach((query, index) => {
    const previousRefId = previousQueries[index].refId;

    // A refId still present elsewhere means the queries were reordered, not renamed.
    if (query.refId !== previousRefId && !currentRefIds.has(previousRefId) && !previousRefIds.has(query.refId)) {
      renames.set(previousRefId, query.refId);
    }
  });

  return renames;
}

function isQueryConditionItem(
  item: ConditionalRenderingGroupSpec['items'][number]
): item is QueryConditionalRenderingGroupSpec['items'][number] {
  return item.kind !== 'ConditionalRenderingData';
}

export function getQueryConditionalRendering(
  queryRunner: SceneQueryRunner | undefined
): QueryConditionalRenderingBehaviour | undefined {
  return queryRunner?.state.$behaviors?.find(
    (behaviour): behaviour is QueryConditionalRenderingBehaviour =>
      behaviour instanceof QueryConditionalRenderingBehaviour
  );
}
