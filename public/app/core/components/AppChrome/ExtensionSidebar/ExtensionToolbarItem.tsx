import { type ExtensionInfo } from '@grafana/data';
import { useFlagAssistantFullscreenWorkspace } from '@grafana/runtime/internal';
import { Dropdown, Menu } from '@grafana/ui';
import {
  ASSISTANT_APP_ID,
  ASSISTANT_ONBOARDING_APP_ID,
  DOCS_PLUGIN_APP_ID,
  PATHFINDER_APP_ID,
} from 'app/core/appPluginIds';

import { NavToolbarSeparator } from '../NavToolbar/NavToolbarSeparator';

import { useExtensionSidebarContext } from './ExtensionSidebarProvider';
import { ExtensionToolbarItemButton } from './ExtensionToolbarItemButton';
import { getComponentIdFromComponentMeta, getComponentMetaFromComponentId } from './extensionSidebarUtils';

type ComponentWithPluginId = ExtensionInfo & { pluginId: string };

type Props = {
  compact?: boolean;
};

const compactAllowedComponents = [ASSISTANT_APP_ID, ASSISTANT_ONBOARDING_APP_ID];
const interactiveLearningPluginIds = [PATHFINDER_APP_ID, DOCS_PLUGIN_APP_ID];

export function ExtensionToolbarItem({ compact }: Props) {
  const {
    availableComponents,
    dockedComponentId: openComponentId,
    setDockedComponentId,
    floatingHidden,
  } = useExtensionSidebarContext();
  // Held hidden, the sidebar reads as closed here, so its button opens (shows) it instead of closing it unseen.
  const dockedComponentId = floatingHidden ? undefined : openComponentId;
  const fullscreenWorkspaceEnabled = useFlagAssistantFullscreenWorkspace();

  // Don't render the toolbar if the only available plugins are interactive learning plugins.
  // They're opened by the interactive learning menu.
  const nonInteractiveLearningPlugins = Array.from(availableComponents.keys()).filter(
    (pluginId) => !interactiveLearningPluginIds.includes(pluginId)
  );
  if (nonInteractiveLearningPlugins.length === 0) {
    return null;
  }

  const dockedMeta = dockedComponentId ? getComponentMetaFromComponentId(dockedComponentId) : null;

  const renderPluginButton = (pluginId: string, components: ComponentWithPluginId[]) => {
    // Don't render any button for the interactive learning plugins.
    // They're opened by the interactive learning button.
    if (interactiveLearningPluginIds.includes(pluginId)) {
      return null;
    }
    // With the workspace flag on, the assistant has its own Chat/Workspace buttons (`AssistantToolbarButtons`
    // in `SingleTopBar`) instead of the generic extension-sidebar button for this plugin
    if (fullscreenWorkspaceEnabled && pluginId === ASSISTANT_APP_ID) {
      return null;
    }

    if (components.length === 1) {
      const component = components[0];
      const componentId = getComponentIdFromComponentMeta(pluginId, component.title);
      const isActive = dockedComponentId === componentId;

      // we now allow more components in the extension sidebar
      // in compact mode we only want to allow the Assistant app right now
      if (compact && !compactAllowedComponents.includes(pluginId)) {
        return null;
      }

      return (
        <ExtensionToolbarItemButton
          key={pluginId}
          isOpen={isActive}
          title={component.title}
          onClick={() => setDockedComponentId(isActive ? undefined : componentId)}
          pluginId={pluginId}
        />
      );
    }

    const isPluginActive = dockedMeta?.pluginId === pluginId;
    const MenuItems = (
      <Menu>
        {components.map((c) => {
          const id = getComponentIdFromComponentMeta(pluginId, c.title);
          return (
            <Menu.Item
              key={id}
              active={dockedComponentId === id}
              label={c.title}
              onClick={() => setDockedComponentId(dockedComponentId === id ? undefined : id)}
            />
          );
        })}
      </Menu>
    );

    return isPluginActive ? (
      <ExtensionToolbarItemButton
        key={pluginId}
        isOpen
        title={dockedMeta?.componentTitle}
        onClick={() => setDockedComponentId(undefined)}
        pluginId={pluginId}
      />
    ) : (
      <Dropdown key={pluginId} overlay={MenuItems} placement="bottom-end">
        <ExtensionToolbarItemButton isOpen={false} pluginId={pluginId} />
      </Dropdown>
    );
  };

  // Don't render the toolbar (or its separators) if nothing actually renders a button
  const buttons = Array.from(availableComponents.entries())
    .map(([pluginId, { addedComponents }]: [string, { addedComponents: ExtensionInfo[] }]) =>
      renderPluginButton(
        pluginId,
        addedComponents.map((c: ExtensionInfo) => ({ ...c, pluginId }))
      )
    )
    .filter(Boolean);

  if (buttons.length === 0) {
    return null;
  }

  return (
    <>
      {/* renders a single `ExtensionToolbarItemButton` for each plugin; if a plugin has multiple components, it renders them inside a `Dropdown` */}
      {buttons.flatMap((button, index, arr) =>
        index < arr.length - 1 ? [button, <NavToolbarSeparator key={`sep-${index}`} />] : [button]
      )}
      <NavToolbarSeparator />
    </>
  );
}
