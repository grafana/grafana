import { type DataSourceComponentV1Props, type ExposedComponentDescriptor } from '@grafana/data';

import { useResolvedComponent } from './useResolvedComponent';

// Core-only: Pass a descriptor from the validated registry, never a caller-supplied owner.
export function usePluginComponentFromDescriptor<Props extends DataSourceComponentV1Props = DataSourceComponentV1Props>(
  entry: ExposedComponentDescriptor
) {
  return useResolvedComponent<Props>(entry.id, entry.pluginId);
}
