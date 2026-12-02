import uFuzzy from '@leeoniya/ufuzzy';

const ufuzzy = new uFuzzy();

/**
 * Compute the set of labels that match a search string. Each comma-separated term is first tried as a
 * case-insensitive regex; a term that is not a regex hit falls back to fuzzy matching. This mirrors the matching
 * strategy the v1 flame graph uses so highlights are identical.
 */
export function computeMatches(labels: readonly string[], search: string): Set<string> {
  const found = new Set<string>();
  const list = Array.from(labels);

  for (const term of search.split(',')) {
    if (!term) {
      continue;
    }

    if (!regexFilter(list, term, found)) {
      fuzzyFilter(list, term, found);
    }
  }

  return found;
}

function regexFilter(labels: string[], pattern: string, found: Set<string>): boolean {
  let regex: RegExp;
  try {
    regex = new RegExp(pattern, 'i');
  } catch {
    return false;
  }

  let matched = false;
  for (const label of labels) {
    if (regex.test(label)) {
      found.add(label);
      matched = true;
    }
  }
  return matched;
}

function fuzzyFilter(labels: string[], term: string, found: Set<string>): boolean {
  const idxs = ufuzzy.filter(labels, term);
  if (!idxs) {
    return false;
  }

  let matched = false;
  for (const idx of idxs) {
    found.add(labels[idx]);
    matched = true;
  }
  return matched;
}
