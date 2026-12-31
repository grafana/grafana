import { type KgEntity } from '../kg/kgTypes';

/** The cluster and namespace the user chose on the home page. A missing field means any. */
export interface ScopeChoice {
  /** The Knowledge Graph's `env`, which is the cluster. */
  cluster?: string;
  namespace?: string;
}

export const NO_SCOPE: ScopeChoice = {};

export const hasScope = (scope: ScopeChoice): boolean => scope.cluster !== undefined || scope.namespace !== undefined;

/** Whether the service was found in the chosen cluster and namespace. */
export function matchesScope(entity: Pick<KgEntity, 'env' | 'namespace'>, scope: ScopeChoice): boolean {
  return (
    (scope.cluster === undefined || entity.env === scope.cluster) &&
    (scope.namespace === undefined || entity.namespace === scope.namespace)
  );
}

export function filterByScope<T extends Pick<KgEntity, 'env' | 'namespace'>>(
  entities: readonly T[],
  scope: ScopeChoice
): T[] {
  return hasScope(scope) ? entities.filter((entity) => matchesScope(entity, scope)) : [...entities];
}

const nameOrder = new Intl.Collator();

const sorted = (values: Iterable<string | undefined>): string[] =>
  [...new Set([...values].filter((value): value is string => value !== undefined && value !== ''))].sort(
    nameOrder.compare
  );

/**
 * The values the pickers offer: every cluster, and the namespaces that exist in the chosen cluster, so a
 * combination with no service cannot be picked.
 */
export function scopeOptions(
  entities: ReadonlyArray<Pick<KgEntity, 'env' | 'namespace'>>,
  scope: ScopeChoice
): { clusters: string[]; namespaces: string[] } {
  return {
    clusters: sorted(entities.map((entity) => entity.env)),
    namespaces: sorted(
      entities
        .filter((entity) => scope.cluster === undefined || entity.env === scope.cluster)
        .map((entity) => entity.namespace)
    ),
  };
}
