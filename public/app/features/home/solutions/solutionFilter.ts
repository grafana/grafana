import * as z from 'zod/mini';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { contextSrv } from 'app/core/services/context_srv';

import { type SolutionId, type SolutionStats } from './types';

/**
 * localStorage key of the current org's stored scope for a solution card (JSON of a
 * {@link DatasourceBoundFilter}, or {@link WHOLE_FLEET}). Datasource uids are unique per org, so the
 * key carries the org id like Explore's last-used datasource does; the browser profile is the user
 * boundary.
 */
export function solutionFilterStorageKey(solution: SolutionId): string {
  return `grafana.home.${solution}.filter.${contextSrv.user.orgId}`;
}

/** A card scope is picked against one datasource and applies only while the card reads that one. */
export const DatasourceBoundFilterSchema = z.object({
  /** Datasource the values were picked from. */
  datasourceUid: z.string(),
  /** For the "not applied" message when the card resolves another datasource. */
  datasourceName: z.string(),
});

export type DatasourceBoundFilter = z.infer<typeof DatasourceBoundFilterSchema>;

/** Stored string lists: entries trimmed, blanks dropped (a blank regex alternative would match series lacking the label). */
export const TrimmedValues = z.pipe(
  z.array(z.string()),
  z.transform((values) => values.map((value) => value.trim()).filter((value) => value !== ''))
);

/**
 * Stored JSON → filter. Null for a missing/malformed value or one that selects nothing: both mean
 * the card runs unscoped.
 */
export function parseStoredFilter<T extends DatasourceBoundFilter>(
  raw: string | undefined,
  schema: z.ZodMiniType<T>,
  isEmpty: (filter: T) => boolean
): T | null {
  if (!raw) {
    return null;
  }
  let json: unknown;
  try {
    json = JSON.parse(raw);
  } catch {
    return null;
  }
  const result = schema.safeParse(json);
  return result.success && !isEmpty(result.data) ? result.data : null;
}

/**
 * Stored in a filter's place when the user clears a card that has a default scope: the whole
 * fleet, by choice. Deleting the key instead would bring the default back.
 */
export const WHOLE_FLEET = 'all';

/**
 * What is stored for a card: nothing, so its default scope applies; the user's pick of the whole
 * fleet; or a filter.
 */
export type StoredScope<T> = { kind: 'default' } | { kind: 'all' } | { kind: 'filter'; filter: T };

/** Reads a card's stored value in one place, so its data and its filter dialog agree on the scope that applies. */
export function readStoredScope<T>(raw: string, parse: (raw: string) => T | null): StoredScope<T> {
  if (raw === '') {
    return { kind: 'default' };
  }
  const filter = parse(raw);
  // Whatever else is stored, an emptied or unreadable filter included, is a pick of the whole fleet.
  return filter ? { kind: 'filter', filter } : { kind: 'all' };
}

/** The filter scopes only the datasource it was saved for; any other datasource runs unscoped. */
export function scopeFor<T extends DatasourceBoundFilter>(
  filter: T | null,
  ds: Pick<DataSourceInstanceListItem, 'uid'>
): T | null {
  return filter && filter.datasourceUid === ds.uid ? filter : null;
}

/** Stats for a scoped query that matched nothing. Null when the card ran unscoped: an empty fleet stays blank. */
export function noMatchStats(scoped: boolean, primary: string): SolutionStats | null {
  return scoped ? { primary, secondary: t('home.solutions.filter.no-match-hint', 'Adjust the filters') } : null;
}
