import { type ExposedComponentDescriptor } from '@grafana/data';

type UseExposedComponentDescriptor = (id: string) => {
  entry: ExposedComponentDescriptor | undefined;
  loading: boolean;
  error?: Error;
};

let singleton: UseExposedComponentDescriptor | undefined;

/** @internal */
export function setExposedComponentDescriptorHook(hook: UseExposedComponentDescriptor) {
  if (singleton && process.env.NODE_ENV !== 'test') {
    throw new Error('setExposedComponentDescriptorHook() should only be called once, when Grafana is starting.');
  }
  singleton = hook;
}

/** @alpha */
export function useExposedComponentDescriptor(id: string) {
  if (!singleton) {
    throw new Error('useExposedComponentDescriptor() can only be used after Grafana has started.');
  }
  return singleton(id);
}
