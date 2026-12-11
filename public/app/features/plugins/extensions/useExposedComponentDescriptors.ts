import { useExposedComponentDescriptorRegistry } from './ExposedComponentDescriptorsContext';

export function useExposedComponentDescriptors(datasource?: string) {
  const { registry, ...status } = useExposedComponentDescriptorRegistry();
  return { ...status, entries: registry?.list(datasource) ?? [] };
}

export function useExposedComponentDescriptor(id: string) {
  const { registry, ...status } = useExposedComponentDescriptorRegistry();
  return { ...status, entry: registry?.get(id) };
}
