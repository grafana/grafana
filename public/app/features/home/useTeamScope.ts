import { useEffect } from 'react';

import { useForceUpdate } from '@grafana/ui';

import { teamScopeNow, teamScopeOn } from './ownedScope';

/**
 * Whether the homepage keeps to what the viewer's teams own, as it does on a stack with a
 * Knowledge Graph. Undefined until the stack's data sources have been read: whatever depends on
 * the answer waits for it.
 */
export function useTeamScope(): boolean | undefined {
  const forceUpdate = useForceUpdate();
  // Read as it stands, so a page that mounts again has the answer on its first render and
  // repaints nothing.
  const scope = teamScopeNow();
  const known = scope !== undefined;
  useEffect(() => {
    if (known) {
      return;
    }
    let mounted = true;
    teamScopeOn().then(() => {
      if (mounted) {
        forceUpdate();
      }
    });
    return () => {
      mounted = false;
    };
  }, [known, forceUpdate]);
  return scope;
}
