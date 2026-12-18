import { type KgEntity, type KgInsight, SEVERITY_RANK } from '../kg/kgTypes';

export interface Recommendation {
  /** The entity's id, which is unique in the search response. */
  id: number;
  entity: KgEntity;
  /** The most urgent insight on the entity. */
  insight: KgInsight;
  /** How many more insights the entity has, so the card can say there is more to see. */
  otherInsightCount: number;
}

const nameOrder = new Intl.Collator();

const rank = (insight: KgInsight) => (insight.severity ? SEVERITY_RANK[insight.severity] : 0);

function byUrgency(a: KgInsight, b: KgInsight): number {
  return rank(b) - rank(a) || nameOrder.compare(a.name, b.name);
}

// An insight can fire for several label sets, so one name can repeat on an entity. It counts once.
function distinctInsights(insights: readonly KgInsight[]): KgInsight[] {
  const byName = new Map<string, KgInsight>();
  for (const insight of insights) {
    const seen = byName.get(insight.name);
    if (!seen || byUrgency(insight, seen) < 0) {
      byName.set(insight.name, insight);
    }
  }
  return [...byName.values()].sort(byUrgency);
}

/**
 * Turns the insights on the searched services into recommendations: one per service, for its most urgent
 * insight, so each service appears once. The most urgent come first, then the services with more insights,
 * then by name. A service with no insights has nothing to recommend.
 */
export function deriveRecommendations(entities: readonly KgEntity[], limit: number): Recommendation[] {
  const all = entities.flatMap((entity): Recommendation[] => {
    const [insight, ...others] = distinctInsights(entity.insights);
    return insight ? [{ id: entity.id, entity, insight, otherInsightCount: others.length }] : [];
  });

  return all
    .sort(
      (a, b) =>
        rank(b.insight) - rank(a.insight) ||
        b.otherInsightCount - a.otherInsightCount ||
        nameOrder.compare(a.entity.name, b.entity.name) ||
        nameOrder.compare(a.insight.name, b.insight.name) ||
        a.id - b.id
    )
    .slice(0, Math.max(0, limit));
}
