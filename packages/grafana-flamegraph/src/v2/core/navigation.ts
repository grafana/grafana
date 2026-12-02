import { useCallback, useMemo, useState } from 'react';

import { type Profile } from './profile';
import { computeMatches } from './search';

export interface Focus {
  itemIndexes: number[];
  label: string;
}

/**
 * Shared interaction state across visualizations. `search`, `focus`, and `sandwich` are the three things that sync
 * when two visualizations are shown side by side. State is shared when, and only when, the host passes the same
 * navigation object to each visualization.
 */
export interface ProfileNavigation {
  search: string;
  setSearch(query: string): void;
  readonly matches: Set<string> | undefined;

  focus: Focus | undefined;
  setFocus(focus: Focus | undefined): void;

  sandwich: string | undefined;
  setSandwich(label: string | undefined): void;

  reset(): void;
}

export function useProfileNavigation(profile: Profile | undefined): ProfileNavigation {
  const [search, setSearch] = useState('');
  const [focus, setFocus] = useState<Focus | undefined>(undefined);
  const [sandwich, setSandwich] = useState<string | undefined>(undefined);

  const matches = useMemo(() => {
    if (!search || !profile) {
      return undefined;
    }
    return computeMatches(profile.getUniqueLabels(), search);
  }, [search, profile]);

  const reset = useCallback(() => {
    setSearch('');
    setFocus(undefined);
    setSandwich(undefined);
  }, []);

  return useMemo(
    () => ({ search, setSearch, matches, focus, setFocus, sandwich, setSandwich, reset }),
    [search, matches, focus, sandwich, reset]
  );
}

/**
 * Return the navigation passed by the host, or a private internal one when none is passed. The internal navigation is
 * always created so the hook order stays stable; it is unused when an external navigation is provided.
 */
export function useResolvedNavigation(
  profile: Profile,
  external: ProfileNavigation | undefined
): ProfileNavigation {
  const internal = useProfileNavigation(profile);
  return external ?? internal;
}
