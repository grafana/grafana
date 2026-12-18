import { useCallback, useSyncExternalStore } from 'react';

export type VariableCreateScope = 'dashboard' | 'folder' | 'global';

// Keyed by the variable's scene key, which survives a type change, so the chosen scope
// is kept when the editor remounts with the replacement variable.
const scopes = new Map<string, VariableCreateScope>();
const creating = new Set<string>();
const listeners = new Set<() => void>();

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

function notify() {
  listeners.forEach((listener) => listener());
}

export function getVariableCreateScope(key: string | undefined): VariableCreateScope {
  return (key && scopes.get(key)) || 'dashboard';
}

export function setVariableCreateScope(key: string | undefined, scope: VariableCreateScope) {
  if (!key) {
    return;
  }
  if (scope === 'dashboard') {
    scopes.delete(key);
  } else {
    scopes.set(key, scope);
  }
  notify();
}

export function clearVariableCreateScope(key: string | undefined) {
  setVariableCreateScope(key, 'dashboard');
}

export function useVariableCreateScope(
  key: string | undefined
): [VariableCreateScope, (scope: VariableCreateScope) => void] {
  const scope = useSyncExternalStore(subscribe, () => getVariableCreateScope(key));
  const setScope = useCallback((next: VariableCreateScope) => setVariableCreateScope(key, next), [key]);
  return [scope, setScope];
}

export function isCreatingScopedVariable(key: string | undefined): boolean {
  return Boolean(key && creating.has(key));
}

export function setCreatingScopedVariable(key: string | undefined, isCreating: boolean) {
  if (!key) {
    return;
  }
  if (isCreating) {
    creating.add(key);
  } else {
    creating.delete(key);
  }
  notify();
}

/** True while a global or folder variable is being created from this variable. */
export function useIsCreatingScopedVariable(key: string | undefined): boolean {
  return useSyncExternalStore(subscribe, () => isCreatingScopedVariable(key));
}
