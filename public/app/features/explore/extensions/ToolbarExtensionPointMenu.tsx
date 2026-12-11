import { type ReactElement, useMemo, type JSX } from 'react';

import { type PluginExtensionLink } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { Menu } from '@grafana/ui';
import { truncateTitle } from 'app/features/plugins/extensions/utils';

import { NOTEBOOK_PICKER_EXTENSION_ID, RECENT_NOTEBOOK_EXTENSION_ID } from './getExploreExtensionConfigs';

type Props = {
  extensions: PluginExtensionLink[];
  onSelect: (extension: PluginExtensionLink) => void;
};

export function ToolbarExtensionPointMenu({ extensions, onSelect }: Props): ReactElement | null {
  const { categorised, uncategorised } = useExtensionLinksByCategory(extensions);
  const showDivider = uncategorised.length > 0 && Object.keys(categorised).length > 0;
  const hasRecentNotebook = extensions.some(({ id }) => id === RECENT_NOTEBOOK_EXTENSION_ID);

  return (
    <Menu style={hasRecentNotebook ? { maxWidth: 'min(260px, calc(100vw - 32px))' } : undefined}>
      <>
        {Object.keys(categorised).map((category) => (
          <Menu.Group key={category} label={truncateTitle(category, 25)}>
            {renderItems(categorised[category], onSelect)}
          </Menu.Group>
        ))}
        {showDivider && <Menu.Divider key="divider" />}
        {renderItems(uncategorised, onSelect)}
      </>
    </Menu>
  );
}

function renderItems(extensions: PluginExtensionLink[], onSelect: (link: PluginExtensionLink) => void): JSX.Element[] {
  return extensions.map((extension) => {
    const dataTestId = selectors.pages.Explore.toolbar.add(extension.title);
    const isRecentNotebook = extension.id === RECENT_NOTEBOOK_EXTENSION_ID;
    const isNotebookPicker = extension.id === NOTEBOOK_PICKER_EXTENSION_ID;

    return (
      <Menu.Item
        testId={dataTestId}
        ariaLabel={extension.title}
        icon={extension?.icon || 'plug'}
        key={extension.id}
        label={isRecentNotebook || isNotebookPicker ? extension.title : truncateTitle(extension.title, 25)}
        showLabelTooltipOnOverflow={isRecentNotebook}
        onClick={(event) => {
          if (extension.path) {
            return onSelect(extension);
          }
          extension.onClick?.(event);
        }}
      />
    );
  });
}

type ExtensionLinksResult = {
  uncategorised: PluginExtensionLink[];
  categorised: Record<string, PluginExtensionLink[]>;
};

function useExtensionLinksByCategory(extensions: PluginExtensionLink[]): ExtensionLinksResult {
  return useMemo(() => {
    const uncategorised: PluginExtensionLink[] = [];
    const categorised: Record<string, PluginExtensionLink[]> = {};

    for (const link of extensions) {
      if (!link.category) {
        uncategorised.push(link);
        continue;
      }

      if (!Array.isArray(categorised[link.category])) {
        categorised[link.category] = [];
      }
      categorised[link.category].push(link);
      continue;
    }

    return {
      uncategorised,
      categorised,
    };
  }, [extensions]);
}
