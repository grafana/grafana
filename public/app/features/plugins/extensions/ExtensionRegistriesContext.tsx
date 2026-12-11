import { type PropsWithChildren, createContext, useContext } from 'react';

import { type AddedComponentsRegistry } from 'app/features/plugins/extensions/registry/AddedComponentsRegistry';
import { type AddedFunctionsRegistry } from 'app/features/plugins/extensions/registry/AddedFunctionsRegistry';
import { type AddedLinksRegistry } from 'app/features/plugins/extensions/registry/AddedLinksRegistry';
import { type ExposedComponentsRegistry } from 'app/features/plugins/extensions/registry/ExposedComponentsRegistry';

import {
  ExposedComponentDescriptorsContext,
  useExposedComponentDescriptorsState,
} from './ExposedComponentDescriptorsContext';
import { type PluginExtensionRegistries } from './registry/types';

export interface ExtensionRegistriesContextType {
  registries?: PluginExtensionRegistries;
}

// Using a different context for each registry to avoid unnecessary re-renders
const AddedLinksRegistryContext = createContext<AddedLinksRegistry | undefined>(undefined);
const AddedComponentsRegistryContext = createContext<AddedComponentsRegistry | undefined>(undefined);
const AddedFunctionsRegistryContext = createContext<AddedFunctionsRegistry | undefined>(undefined);
const ExposedComponentsRegistryContext = createContext<ExposedComponentsRegistry | undefined>(undefined);

export function useAddedLinksRegistry(): AddedLinksRegistry {
  const context = useContext(AddedLinksRegistryContext);
  if (!context) {
    throw new Error('No `AddedLinksRegistryContext` found.');
  }
  return context;
}

export function useAddedComponentsRegistry(): AddedComponentsRegistry {
  const context = useContext(AddedComponentsRegistryContext);
  if (!context) {
    throw new Error('No `AddedComponentsRegistryContext` found.');
  }
  return context;
}

export function useAddedFunctionsRegistry(): AddedFunctionsRegistry {
  const context = useContext(AddedFunctionsRegistryContext);
  if (!context) {
    throw new Error('No `AddedFunctionsRegistry` found.');
  }
  return context;
}

export function useExposedComponentsRegistry(): ExposedComponentsRegistry {
  const context = useContext(ExposedComponentsRegistryContext);
  if (!context) {
    throw new Error('No `ExposedComponentsRegistryContext` found.');
  }
  return context;
}

export const ExtensionRegistriesProvider = ({
  registries,
  children,
}: PropsWithChildren<ExtensionRegistriesContextType>) => {
  const descriptorState = useExposedComponentDescriptorsState();
  if (!registries) {
    return null;
  }

  return (
    <AddedLinksRegistryContext.Provider value={registries.addedLinksRegistry}>
      <AddedComponentsRegistryContext.Provider value={registries.addedComponentsRegistry}>
        <AddedFunctionsRegistryContext.Provider value={registries.addedFunctionsRegistry}>
          <ExposedComponentsRegistryContext.Provider value={registries.exposedComponentsRegistry}>
            <ExposedComponentDescriptorsContext.Provider value={descriptorState}>
              {children}
            </ExposedComponentDescriptorsContext.Provider>
          </ExposedComponentsRegistryContext.Provider>
        </AddedFunctionsRegistryContext.Provider>
      </AddedComponentsRegistryContext.Provider>
    </AddedLinksRegistryContext.Provider>
  );
};
