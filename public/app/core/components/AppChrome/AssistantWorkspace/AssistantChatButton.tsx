import { css, cx } from '@emotion/css';
import {
  FloatingFocusManager,
  FloatingPortal,
  autoUpdate,
  flip,
  offset,
  safePolygon,
  shift,
  useDismiss,
  useFloating,
  useHover,
  useInteractions,
  useRole,
} from '@floating-ui/react';
import {
  type KeyboardEvent,
  type MouseEvent,
  type ReactElement,
  useCallback,
  useId,
  useState,
  useSyncExternalStore,
} from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { type IconName, Menu, ToolbarButton, getPortalContainer, useStyles2 } from '@grafana/ui';
import { ASSISTANT_APP_ID } from 'app/core/appPluginIds';

import { useExtensionSidebarContext } from '../ExtensionSidebar/ExtensionSidebarProvider';
import {
  canPlaceExtensionSidebar,
  canPopOutExtensionSidebar,
  type ExtensionSidebarPlacement,
  getExtensionSidebarPlacement,
  isExtensionSidebarPoppedOut,
  popInExtensionSidebar,
  popOutExtensionSidebar,
  setExtensionSidebarPlacement,
  subscribeToExtensionSidebarPresentation,
} from '../ExtensionSidebar/extensionSidebarLayout';

/** Long enough that the pointer crossing the button on its way elsewhere does not open the menu. */
const MENU_OPEN_DELAY_MS = 300;

/** Where the Assistant shows: docked on either side of the page, or floating over it. */
type AssistantLayout = ExtensionSidebarPlacement;

/** How the open menu was opened: by hover it leaves focus where it is, with Down arrow it takes it. */
type MenuOpenedBy = 'hover' | 'keyboard';

interface Props {
  assistantComponentId: string;
  /** Whether the Assistant shows; held hidden by a page, it reads as closed. */
  isOpen: boolean;
  icon: ReactElement;
  className?: string;
}

/**
 * The top bar's Chat button. A click shows or hides the Assistant. While `grafana.extensionSidebarPlacements` and
 * floating's flag are on, hovering the button, or pressing Down arrow on it, opens a menu that moves the Assistant to the left
 * or right of the page, floats it, or, while the Assistant can, opens it in a new window. Choosing a layout shows the
 * Assistant if it is hidden.
 */
export function AssistantChatButton({ assistantComponentId, isOpen, icon, className }: Props) {
  const styles = useStyles2(getStyles);
  const { setDockedComponentId } = useExtensionSidebarContext();
  const layout = useAssistantLayout();
  // In its own window the Assistant is in none of the page's layouts; moving it to one brings it back first.
  const poppedOut = useSyncExternalStore(subscribeToExtensionSidebarPresentation, isExtensionSidebarPoppedOut);
  const canChangeLayout = canPlaceExtensionSidebar();
  const [menuOpenedBy, setMenuOpenedBy] = useState<MenuOpenedBy | undefined>(undefined);
  const menuOpen = menuOpenedBy !== undefined;
  // After a click the menu stays shut until the pointer leaves, so it does not cover the Assistant it showed.
  const [hoverPaused, setHoverPaused] = useState(false);
  // The button controls the menu itself, not the wrapper that positions it.
  const menuId = useId();

  const { refs, floatingStyles, context } = useFloating({
    open: menuOpen,
    // Hover opens it; hover and dismissal close it.
    onOpenChange: (open) => setMenuOpenedBy(open ? 'hover' : undefined),
    placement: 'bottom-end',
    middleware: [offset(8), flip(), shift({ padding: 8 })],
    whileElementsMounted: autoUpdate,
  });
  const hover = useHover(context, {
    enabled: canChangeLayout && !hoverPaused,
    delay: { open: MENU_OPEN_DELAY_MS },
    handleClose: safePolygon(),
  });
  const dismiss = useDismiss(context, { enabled: canChangeLayout });
  const role = useRole(context, { enabled: canChangeLayout, role: 'menu' });
  const { getReferenceProps, getFloatingProps } = useInteractions([hover, dismiss, role]);
  // Callbacks, so `refs` is read when React attaches the elements rather than while rendering.
  const setButtonElement = useCallback((element: HTMLButtonElement | null) => refs.setReference(element), [refs]);
  const setMenuElement = useCallback((element: HTMLDivElement | null) => refs.setFloating(element), [refs]);

  const show = () => {
    if (!isOpen) {
      setDockedComponentId(assistantComponentId);
    }
  };

  const moveTo = (next: AssistantLayout) => {
    setMenuOpenedBy(undefined);
    if (poppedOut) {
      popInExtensionSidebar();
    }
    setExtensionSidebarPlacement(next, 'chat_menu');
    show();
  };

  const openInNewWindow = () => {
    setMenuOpenedBy(undefined);
    if (poppedOut) {
      return;
    }
    show();
    popOutExtensionSidebar();
  };

  // A layout reads as current only while the Assistant shows in it; closed, or in its own window, none does.
  const isLayoutShown = isOpen && !poppedOut;

  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (event.key === 'ArrowDown' && canChangeLayout) {
      event.preventDefault();
      setMenuOpenedBy('keyboard');
    }
  };

  // Held hidden by a page reads as hidden, so this shows it; opening releases the page's hold.
  const onClick = (event: MouseEvent<HTMLButtonElement>) => {
    setMenuOpenedBy(undefined);
    // Only a pointer click pauses hover: Enter or Space leave no pointer on the button to leave and resume it.
    if (event.detail > 0) {
      setHoverPaused(true);
    }
    setDockedComponentId(isOpen ? undefined : assistantComponentId);
  };

  return (
    <>
      <ToolbarButton
        ref={setButtonElement}
        icon={icon}
        variant={isOpen ? 'active' : 'default'}
        className={className}
        data-testid={`extension-toolbar-button-${isOpen ? 'close' : 'open'}`}
        // With the layout menu, `aria-expanded` says whether the menu shows; `aria-pressed` says whether the
        // Assistant does.
        aria-expanded={isOpen}
        aria-pressed={isOpen}
        aria-label={
          isOpen
            ? t('navigation.extension-sidebar.assistant-close', 'Close Grafana Assistant')
            : t('navigation.extension-sidebar.assistant-open', 'Open Grafana Assistant')
        }
        aria-keyshortcuts={canChangeLayout ? 'ArrowDown' : undefined}
        // The menu opens on hover, so a tooltip would cover it.
        tooltip={
          canChangeLayout
            ? undefined
            : isOpen
              ? t('navigation.extension-sidebar.assistant-close-tooltip', 'Close Chat')
              : t('navigation.extension-sidebar.assistant-open-tooltip', 'Open Chat')
        }
        {...getReferenceProps({
          onKeyDown,
          onClick,
          onPointerLeave: () => setHoverPaused(false),
          'aria-controls': menuOpen ? menuId : undefined,
        })}
      >
        {t('navigation.extension-sidebar.assistant-label', 'Chat')}
      </ToolbarButton>
      {menuOpen && (
        // FloatingPortal keeps the menu in the tab order right after the button, where Grafana renders its overlays.
        <FloatingPortal root={getPortalContainer()}>
          {/* Closing with focus inside, e.g. via Escape, returns focus to the button. Hover closes don't move focus. */}
          <FloatingFocusManager context={context} modal={false} initialFocus={-1} returnFocus>
            <div
              ref={setMenuElement}
              className={styles.menu}
              style={floatingStyles}
              // Only positions the menu inside it, so it takes no role or name of its own: one menu, not two nested.
              {...getFloatingProps({
                role: 'presentation',
                'aria-labelledby': undefined,
              })}
            >
              <Menu
                // Down arrow on a hover-opened menu remounts it, so it takes focus as a keyboard-opened one does.
                key={menuOpenedBy}
                id={menuId}
                ariaLabel={t('navigation.assistant-toolbar-button.menu', 'Grafana Assistant layout')}
                // Tab and Shift+Tab close it, as they close Grafana's other menus, and focus goes back to the button.
                onClose={() => setMenuOpenedBy(undefined)}
                onOpen={(focusOnItem) => {
                  if (menuOpenedBy === 'hover') {
                    // The menu focuses its first item when it opens; -1 focuses none.
                    focusOnItem(-1);
                  }
                }}
              >
                <Menu.Group label={t('navigation.assistant-toolbar-button.move', 'Move Assistant')}>
                  {getLayoutOptions().map((option) => (
                    <Menu.Item
                      key={option.value}
                      label={option.label}
                      ariaLabel={option.label}
                      icon={option.icon}
                      role="menuitemradio"
                      ariaChecked={isLayoutShown && layout === option.value}
                      className={cx(isLayoutShown && layout === option.value && styles.itemSelected)}
                      onClick={() => moveTo(option.value)}
                    />
                  ))}
                  {(poppedOut || canPopOutExtensionSidebar()) && (
                    <Menu.Item
                      label={t('navigation.assistant-toolbar-button.pop-out', 'Pop out')}
                      ariaLabel={t('navigation.assistant-toolbar-button.pop-out', 'Pop out')}
                      icon="external-link-alt"
                      role="menuitemradio"
                      ariaChecked={poppedOut}
                      className={cx(poppedOut && styles.itemSelected)}
                      onClick={openInNewWindow}
                    />
                  )}
                </Menu.Group>
              </Menu>
            </div>
          </FloatingFocusManager>
        </FloatingPortal>
      )}
    </>
  );
}

interface LayoutOption {
  value: AssistantLayout;
  label: string;
  icon: IconName;
}

function getLayoutOptions(): LayoutOption[] {
  return [
    { value: 'left', label: t('navigation.assistant-toolbar-button.left', 'Left'), icon: 'web-section-alt' },
    { value: 'right', label: t('navigation.assistant-toolbar-button.right', 'Right'), icon: 'web-section' },
    {
      value: 'floating',
      label: t('navigation.assistant-toolbar-button.floating', 'Floating'),
      icon: 'gf-floating-panel',
    },
  ];
}

/** The layout the Assistant shows in, or, while it is hidden, the one it opens in. */
function useAssistantLayout(): AssistantLayout {
  return useSyncExternalStore(subscribeToExtensionSidebarPresentation, () =>
    getExtensionSidebarPlacement(ASSISTANT_APP_ID)
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  menu: css({
    zIndex: theme.zIndex.portal,
  }),
  // The current layout, marked as the nav marks the current page: its active-item background, label and icon colours,
  // and a medium label. It stays marked under the pointer.
  itemSelected: css({
    '&, &:hover, &:focus-visible': {
      background: theme.components.navmenu.activeItemBackground,
      color: theme.components.navmenu.activeItemText,
      fontWeight: theme.typography.fontWeightMedium,
      svg: {
        color: theme.components.navmenu.activeItemText,
      },
    },
    '@media (forced-colors: active)': {
      outline: '1px solid Highlight',
    },
  }),
});
