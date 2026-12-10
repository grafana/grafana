import { isEqual, omit, uniqWith } from 'lodash';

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
 * Hides the queries of its parent `SceneQueryRunner` whose conditional rendering group evaluates to hidden, and re-runs
 * the panel when a group result changes. Hidden queries get the query `hide` flag: their responses are dropped from
 * the panel, while whether they are still executed depends on their data source.
 *
 * Queries hidden by a condition keep their authored `hide` value in the save model: serializers read it through
 * `getAuthoredHide`.
 */
export class QueryConditionalRenderingBehaviour extends SceneObjectBase<QueryConditionalRenderingBehaviourState> {
  /** Stops watching each active group, see `_watchGroup` */
  private _unwatchGroups = new Map<ConditionalRenderingGroup, () => void>();
  /** Gated queries removed from the runner, by `refId`, so they get their condition back if restored unchanged */
  private _removedQueries = new Map<string, RemovedQuery>();
  /**
   * The runner queries as last synced, with a copy of each: some editors change the queries in place, e.g. changing
   * the panel data source renumbers the queries it keeps.
   */
  private _seenQueries: SeenQuery[] = [];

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
          const seenQueries = this._seenQueries;
          this._seenQueries = snapshotQueries(newState.queries);
          const unhiddenRefIds = this._syncWithQueries(seenQueries, newState.queries, queryRunner);
          this._applyConditions(queryRunner, unhiddenRefIds);
        }
      })
    );

    this._seenQueries = snapshotQueries(queryRunner.state.queries);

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
   * - a renamed query (the same query object with a new `refId`, or a query replaced at the same position by one with a
   *   new `refId`) keeps its group and condition hide under its new `refId`;
   * - the group and condition hide of a removed query are set aside: a query added back with its `refId` and its exact
   *   content (e.g. by undo) gets them back, while any other query reusing its `refId` starts without a condition;
   * - a duplicate of gated queries (same content apart from `refId` and `hide`) gets a copy of their group and of the
   *   condition hide it carries, as long as they all have the same group. Otherwise it gets no group and a `hide` it
   *   carries from their conditions is dropped: its `refId` is returned so the caller unhides it.
   */
  private _syncWithQueries(
    seenQueries: SeenQuery[],
    queries: SceneDataQuery[],
    queryRunner: SceneQueryRunner
  ): Set<string> {
    const renames = findRenames(seenQueries, queries);
    const previousQueries = seenQueries.map((seen) => seen.copy);
    const currentRefIds = new Set(queries.map((query) => query.refId));
    const refIds: string[] = [];
    const groups: ConditionalRenderingGroup[] = [];
    const conditionallyHidden: string[] = [];
    const unhiddenRefIds = new Set<string>();
    const renamedRefIds = new Set(renames.values());
    let changed = false;

    this.state.refIds.forEach((previousRefId, index) => {
      const group = this.state.groups[index];
      const refId = renames.get(previousRefId) ?? previousRefId;
      const isConditionallyHidden = this.state.conditionallyHidden.includes(previousRefId);
      // Another query renamed to this refId replaces this one, e.g. when changing the data source drops this query and
      // renumbers the next one.
      const isReplaced = !renames.has(previousRefId) && renamedRefIds.has(previousRefId);

      if (isReplaced || !currentRefIds.has(refId)) {
        const query = previousQueries.find((previous) => previous.refId === previousRefId);
        if (query && !isReplaced) {
          this._removedQueries.set(previousRefId, { query, group, conditionallyHidden: isConditionallyHidden });
        }
        this._unwatchGroups.get(group)?.();
        this._unwatchGroups.delete(group);
        changed = true;
        return;
      }

      changed ||= refId !== previousRefId;
      refIds.push(refId);
      groups.push(group);
      if (isConditionallyHidden) {
        conditionallyHidden.push(refId);
      }
    });

    const previousRefIds = new Set(previousQueries.map((query) => query.refId));
    const addedGroups: ConditionalRenderingGroup[] = [];

    for (const query of queries) {
      if (previousRefIds.has(query.refId) || renamedRefIds.has(query.refId)) {
        this._removedQueries.delete(query.refId);
        continue;
      }

      const removed = this._removedQueries.get(query.refId);
      this._removedQueries.delete(query.refId);

      if (removed && isEqual(removed.query, query)) {
        refIds.push(query.refId);
        groups.push(removed.group);
        addedGroups.push(removed.group);
        if (removed.conditionallyHidden) {
          conditionallyHidden.push(query.refId);
        }
        changed = true;
        continue;
      }

      const originals = previousQueries.filter(
        (previous) =>
          refIds.includes(previous.refId) &&
          isEqual(omit(previous, COPY_IGNORED_FIELDS), omit(query, COPY_IGNORED_FIELDS))
      );

      if (originals.length === 0) {
        continue;
      }

      // The editors copy the `hide` of the original query or reset it, so a copied `hide` comes from a condition when
      // every original carrying one was hidden by its condition.
      const hiddenOriginals = originals.filter((original) => original.hide);
      const hideFromCondition =
        Boolean(query.hide) &&
        hiddenOriginals.length > 0 &&
        hiddenOriginals.every((original) => conditionallyHidden.includes(original.refId));
      const models = uniqWith(
        originals.map((original) => groups[refIds.indexOf(original.refId)].serialize()),
        isEqual
      );

      if (models.length > 1) {
        if (hideFromCondition) {
          unhiddenRefIds.add(query.refId);
        }
        continue;
      }

      const copy = ConditionalRenderingGroup.deserialize(models[0]);
      refIds.push(query.refId);
      groups.push(copy);
      addedGroups.push(copy);
      if (hideFromCondition) {
        conditionallyHidden.push(query.refId);
      }
      changed = true;
    }

    if (changed) {
      this.setState({ refIds, groups, conditionallyHidden });

      // Watched once in the state, so their conditions can look up variables through this behaviour.
      for (const group of addedGroups) {
        this._watchGroup(group, queryRunner);
      }
    }

    return unhiddenRefIds;
  }

  /**
   * Sets the `hide` flag of each gated query to its authored value, or to true while its group evaluates to hidden,
   * and unhides the ungated queries of `unhiddenRefIds`; returns whether any query changed.
   */
  private _applyConditions(queryRunner: SceneQueryRunner, unhiddenRefIds = new Set<string>()): boolean {
    if (!getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaDashboardsQueryConditionalRendering, false)) {
      return false;
    }

    const conditionallyHidden = new Set(this.state.conditionallyHidden);
    let queriesChanged = false;

    const queries = queryRunner.state.queries.map((query) => {
      const group = this.getGroup(query.refId);

      if (!group) {
        if (query.hide && unhiddenRefIds.has(query.refId)) {
          queriesChanged = true;
          return { ...query, hide: false };
        }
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

interface RemovedQuery {
  /** The query as last seen in the runner */
  query: SceneDataQuery;
  group: ConditionalRenderingGroup;
  conditionallyHidden: boolean;
}

/** Query fields ignored when matching a copy to its original: the editors give it a new one, or reset its `hide` */
const COPY_IGNORED_FIELDS = ['refId', 'hide'];

interface SeenQuery {
  query: SceneDataQuery;
  /** A copy of `query` as it was when seen */
  copy: SceneDataQuery;
}

function snapshotQueries(queries: SceneDataQuery[]): SeenQuery[] {
  return queries.map((query) => ({ query, copy: { ...query } }));
}

/**
 * Returns the `refId` renames between the seen queries and the current ones, mapping each previous `refId` to its new
 * one: the `refId` of a query changed in place, or a query replaced at the same position by one with a new `refId`.
 */
function findRenames(seenQueries: SeenQuery[], queries: SceneDataQuery[]): Map<string, string> {
  const renames = new Map<string, string>();

  for (const query of queries) {
    const seen = seenQueries.find((seenQuery) => seenQuery.query === query);
    if (seen && seen.copy.refId !== query.refId) {
      renames.set(seen.copy.refId, query.refId);
    }
  }

  if (seenQueries.length !== queries.length) {
    return renames;
  }

  const previousRefIds = new Set(seenQueries.map((seen) => seen.copy.refId));
  const currentRefIds = new Set(queries.map((query) => query.refId));
  const renamedRefIds = new Set(renames.values());

  queries.forEach((query, index) => {
    const previousRefId = seenQueries[index].copy.refId;

    // A refId still present elsewhere means the queries were reordered, not renamed.
    if (
      query.refId !== previousRefId &&
      !renames.has(previousRefId) &&
      !renamedRefIds.has(query.refId) &&
      !currentRefIds.has(previousRefId) &&
      !previousRefIds.has(query.refId)
    ) {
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
