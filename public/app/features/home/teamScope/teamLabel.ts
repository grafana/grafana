import { uniq } from 'lodash';

// Any run of separator characters between or around the name's letter/digit runs. Go's RE2, which
// compiles label matchers, supports \p{...} classes; a JS RegExp needs the `u` flag for them.
const SEPARATORS = '[^\\p{L}\\p{N}]*';

/**
 * Regex pattern matching any labeling convention of a team name: only the
 * letter/digit runs must appear, with arbitrary separators (or none) between
 * and around them. "Team (US)" matches "Team (US)", "team-us" or "TeamUS" —
 * but not "team-us-2", since a label matcher is anchored to the whole value.
 * Null for names without any letters or digits.
 */
function toTolerantPattern(teamName: string): string | null {
  // Runs of letters/digits contain no regex metacharacters, so no escaping is needed.
  const runs = teamName.match(/[\p{L}\p{N}]+/gu);
  return runs && SEPARATORS + runs.join(SEPARATORS) + SEPARATORS;
}

/**
 * Regex pattern matching a team label that names any of `teamNames`, under any labeling
 * convention. Null when no name has letters or digits.
 */
export function tolerantTeamsPattern(teamNames: string[]): string | null {
  const patterns = uniq(teamNames.map(toTolerantPattern).filter((pattern): pattern is string => pattern !== null));
  return patterns.length > 0 ? patterns.join('|') : null;
}

/**
 * The browser's equivalent of an RE2 `(?i)` label matcher on `pattern`: case-insensitive and
 * anchored to the whole label.
 */
export function teamLabelRegex(pattern: string): RegExp {
  // `u` for the \p{...} classes.
  return new RegExp(`^(?:${pattern})$`, 'iu');
}
