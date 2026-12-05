import { createContext, useCallback, useContext, useEffect, useRef } from 'react';
import { useAsyncFn } from 'react-use';

import { loadExposedComponentDescriptorRegistry } from './registry/ExposedComponentDescriptorRegistry';

interface ExposedComponentDescriptorState {
  registry?: Awaited<ReturnType<typeof loadExposedComponentDescriptorRegistry>>;
  loading: boolean;
  error?: Error;
  load: () => void;
}

export const ExposedComponentDescriptorsContext = createContext<ExposedComponentDescriptorState | undefined>(undefined);

export function useExposedComponentDescriptorsState() {
  const parent = useContext(ExposedComponentDescriptorsContext);
  const [{ value: registry, loading, error }, loadRegistry] = useAsyncFn(loadExposedComponentDescriptorRegistry, []);
  const started = useRef(false);
  const load = useCallback(() => {
    if (!started.current) {
      started.current = true;
      void loadRegistry();
    }
  }, [loadRegistry]);

  return parent ?? { registry, loading: loading || (!registry && !error), error, load };
}

export function useExposedComponentDescriptorRegistry() {
  const context = useContext(ExposedComponentDescriptorsContext);
  const load = context?.load;
  useEffect(() => {
    load?.();
  }, [load]);

  if (!context) {
    throw new Error('No `ExposedComponentDescriptorsContext` found.');
  }

  const { registry, loading, error } = context;
  return { registry, loading, error };
}
