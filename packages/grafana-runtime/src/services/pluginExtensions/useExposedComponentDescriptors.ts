import { type ExposedComponentDescriptor } from '@grafana/data';

type UseExposedComponentDescriptors = (datasource?: string) => {
  entries: ExposedComponentDescriptor[];
  loading: boolean;
  error?: Error;
};

let singleton: UseExposedComponentDescriptors | undefined;

/** @internal */
export function setExposedComponentDescriptorsHook(hook: UseExposedComponentDescriptors) {
  // We allow overriding the registry in tests
  if (singleton && process.env.NODE_ENV !== 'test') {
    throw new Error('setExposedComponentDescriptorsHook() should only be called once, when Grafana is starting.');
  }
  singleton = hook;
}

/** @alpha */
export function useExposedComponentDescriptors(datasource?: string) {
  if (!singleton) {
    throw new Error('useExposedComponentDescriptors() can only be used after Grafana has started.');
  }
  return singleton(datasource);
}
