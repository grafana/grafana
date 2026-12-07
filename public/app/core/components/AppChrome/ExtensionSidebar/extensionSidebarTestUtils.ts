// Test helpers for code that reads `useExtensionSidebarContext()`. Only tests import this file.
import { type ExtensionSidebarContextType, type ExtensionSidebarSlot } from './ExtensionSidebarProvider';
import { getComponentIdFromComponentMeta } from './extensionSidebarUtils';

/** One open sidebar for a mocked context; `componentId` defaults to the plugin's component with `componentTitle`. */
export function createExtensionSidebarSlot({
  pluginId = 'test-plugin',
  componentTitle = 'Test Component',
  componentId = getComponentIdFromComponentMeta(pluginId, componentTitle),
  presentation = 'docked',
  dockSide = 'right',
  floatingHidden = false,
  props,
}: Partial<ExtensionSidebarSlot> & { componentTitle?: string } = {}): ExtensionSidebarSlot {
  return { componentId, pluginId, presentation, dockSide, floatingHidden, props };
}

/**
 * A context with `slots` open (none by default). The single-slot fields describe the last slot, as the provider's do,
 * unless `overrides` sets them.
 */
export function createExtensionSidebarContext(
  overrides: Partial<ExtensionSidebarContextType> = {}
): ExtensionSidebarContextType {
  const slots = overrides.slots ?? [];
  const last = slots[slots.length - 1];
  const context: Omit<
    ExtensionSidebarContextType,
    'floatingHeightOptionsOf' | 'floatingHeightOf' | 'setFloatingHeightOf'
  > = {
    isOpen: last !== undefined,
    dockedComponentId: last?.componentId,
    setDockedComponentId: jest.fn(),
    isComponentOpen: (componentId) => slots.some((slot) => slot.componentId === componentId),
    openComponent: jest.fn(),
    closeComponent: jest.fn(),
    availableComponents: new Map(),
    extensionSidebarWidth: 300,
    setExtensionSidebarWidth: jest.fn(),
    extensionSidebarLeftWidth: 300,
    setExtensionSidebarLeftWidth: jest.fn(),
    extensionSidebarHeight: 320,
    setExtensionSidebarHeight: jest.fn(),
    floatingExtensionSidebarWidth: 480,
    setFloatingExtensionSidebarWidth: jest.fn(),
    floatingWidthOf: () => 480,
    setFloatingWidthOf: jest.fn(),
    floatingHeightOptions: null,
    floatingExtensionSidebarHeight: undefined,
    setFloatingExtensionSidebarHeight: jest.fn(),
    presentation: last?.presentation ?? 'docked',
    dockSide: last?.dockSide ?? 'right',
    floatingHidden: last?.floatingHidden ?? false,
    props: last?.props,
    hiddenSlots: [],
    ...overrides,
    slots,
  };
  // Per plugin, these read the single sidebar's fields unless a test passes its own.
  return {
    ...context,
    floatingHeightOptionsOf: overrides.floatingHeightOptionsOf ?? (() => context.floatingHeightOptions),
    floatingHeightOf: overrides.floatingHeightOf ?? (() => context.floatingExtensionSidebarHeight),
    setFloatingHeightOf:
      overrides.setFloatingHeightOf ?? ((_pluginId, height) => context.setFloatingExtensionSidebarHeight(height)),
  };
}
