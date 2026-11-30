import { type UsePluginComponentResult } from '@grafana/runtime';

import { useResolvedComponent } from './useResolvedComponent';

// Returns a component exposed by a plugin.
// (Exposed components can be defined in plugins by calling .exposeComponent() on the AppPlugin instance.)
export function usePluginComponent<Props extends object = {}>(id: string): UsePluginComponentResult<Props> {
  return useResolvedComponent<Props>(id);
}
