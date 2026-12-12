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
  type ComponentType,
  type KeyboardEvent,
  type MouseEvent,
  type ReactElement,
  useCallback,
  useEffect,
  useId,
  useState,
  useSyncExternalStore,
} from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { reportInteraction } from '@grafana/runtime';
import { type IconName, Menu, ToolbarButton, getPortalContainer, useStyles2 } from '@grafana/ui';
import { ASSISTANT_APP_ID } from 'app/core/appPluginIds';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { useMediaQueryMinWidth } from 'app/core/hooks/useMediaQueryMinWidth';
import { getModKey } from 'app/core/utils/browser';

import { useExtensionSidebarContext } from '../ExtensionSidebar/ExtensionSidebarProvider';
import {
  canPlaceExtensionSidebar,
  canPopOutExtensionSidebar,
  type ExtensionSidebarPlacement,
  type ExtensionSidebarPlacementSource,
  getExtensionSidebarPlacement,
  isExtensionSidebarPoppedOut,
  popInExtensionSidebar,
  popOutExtensionSidebar,
  setExtensionSidebarPlacement,
  subscribeToExtensionSidebarPresentation,
} from '../ExtensionSidebar/extensionSidebarLayout';

/** Long enough that the pointer crossing the button on its way elsewhere does not open the menu. */
const MENU_OPEN_DELAY_MS = 300;

/** Where the Assistant shows: docked on either side of the page or below it, or floating over it. */
type AssistantLayout = ExtensionSidebarPlacement;

/**
 * What shares the window besides the page: the docked nav and the Assistant, the Assistant alone, or nothing. The
 * Assistant shows wherever Move Assistant put it, so the presets that show it leave its placement as it is.
 */
type ArrangePreset = 'with-navigation' | 'without-navigation' | 'page-only';

/** A preset as `grafana_assistant_window_arranged` reports it, in snake_case like the event's other values. */
const PRESET_ANALYTICS_NAMES: Record<ArrangePreset, string> = {
  'with-navigation': 'with_navigation',
  'without-navigation': 'without_navigation',
  'page-only': 'page_only',
};

/** Where a layout or preset was chosen: the menu, or one of the keyboard shortcuts. */
type ChoiceSource = Extract<ExtensionSidebarPlacementSource, 'chat_menu' | 'shortcut'>;

/**
 * The digit after ⌘⌥ (Ctrl+Alt elsewhere) that moves the Assistant, in the menu's order; Pop out follows on 5. Pressed
 * while the Assistant already shows there, a shortcut hides it, and the next press shows it there again. The
 * browser's own ⌘1-9 switches tabs, so the shortcuts add ⌥.
 */
const LAYOUT_SHORTCUT_DIGITS: Record<AssistantLayout, number> = { left: 1, right: 2, bottom: 3, floating: 4 };
const POP_OUT_SHORTCUT_DIGIT = 5;
/** The digit after ⌘⌥⇧ that arranges the window, in the menu's order. Fixed, so it means the same everywhere. */
const PRESET_SHORTCUT_DIGITS: Record<ArrangePreset, number> = {
  'with-navigation': 1,
  'without-navigation': 2,
  'page-only': 3,
};

/** A layout shortcut: the digit pressed, and whether with Shift, for the presets. */
interface LayoutShortcut {
  digit: number;
  shift: boolean;
}

const isApplePlatform = () => getModKey() === '⌘';

/** As a macOS menu writes it, `⌘⌥1`, to keep the hint short; spelled out elsewhere. */
function formatLayoutShortcut({ digit, shift }: LayoutShortcut): string {
  return isApplePlatform() ? `⌘⌥${shift ? '⇧' : ''}${digit}` : `Ctrl+Alt+${shift ? 'Shift+' : ''}${digit}`;
}

const isTextEntry = (target: EventTarget | null) =>
  target instanceof HTMLElement &&
  (target.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName));

/** The layout shortcut a key press makes, if any. Read from the key's position, as ⌥ and ⇧ change the character. */
function readLayoutShortcut(event: globalThis.KeyboardEvent): LayoutShortcut | undefined {
  const apple = isApplePlatform();
  const modifier = apple ? event.metaKey && !event.ctrlKey : event.ctrlKey && !event.metaKey;
  if (!modifier || !event.altKey || event.repeat || event.defaultPrevented) {
    return undefined;
  }
  // Elsewhere Ctrl+Alt is AltGr, which types characters on many keyboards, so text fields keep it.
  if (!apple && isTextEntry(event.target)) {
    return undefined;
  }
  const digit = Number(/^Digit([1-5])$/.exec(event.code)?.[1]);
  return Number.isNaN(digit) ? undefined : { digit, shift: event.shiftKey };
}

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
 * floating's flag are on, hovering the button, or pressing Down arrow on it, opens a menu that moves the Assistant to the left,
 * right or bottom of the page, floats it, or, while the Assistant can, opens it in a new window, and presets that
 * arrange the nav and the Assistant together. Choosing a layout, or a preset that shows the Assistant, shows it if it
 * is hidden. A layout's shortcut, pressed while the Assistant already shows in that layout, hides it instead.
 */
export function AssistantChatButton({ assistantComponentId, isOpen, icon, className }: Props) {
  const styles = useStyles2(getStyles);
  const { chrome } = useGrafana();
  const { megaMenuDocked, megaMenuOpen } = chrome.useState();
  // Below this the nav cannot stay docked (`useResponsiveDockedMegaMenu`), and the nav offers no dock button.
  const canDockNavigation = useMediaQueryMinWidth('xl');
  const { openComponent, closeComponent } = useExtensionSidebarContext();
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
      openComponent(assistantComponentId);
    }
  };

  // Closed as the Chat button closes it, its own window included.
  const hide = () => {
    setMenuOpenedBy(undefined);
    closeComponent(assistantComponentId);
  };

  const moveTo = (next: AssistantLayout, source: ChoiceSource) => {
    setMenuOpenedBy(undefined);
    if (poppedOut) {
      popInExtensionSidebar();
    }
    setExtensionSidebarPlacement(next, source);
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

  const arrange = (preset: ArrangePreset, source: ChoiceSource) => {
    setMenuOpenedBy(undefined);
    reportInteraction('grafana_assistant_window_arranged', { preset: PRESET_ANALYTICS_NAMES[preset], source });
    const withNavigation = preset === 'with-navigation';
    // Docked first, so opening it persists; undocked first, as the nav's own dock button does.
    chrome.setMegaMenuDocked(withNavigation);
    chrome.setMegaMenuOpen(withNavigation);
    if (preset === 'page-only') {
      // Closed as the Chat button closes it, its own window included. Not popped in first: that tells the extension
      // the user moved it, so the layout the window floated would stay floating instead of docking again.
      closeComponent(assistantComponentId);
      return;
    }
    // Brought back from its own window, as moving it does, and shown where Move Assistant put it.
    if (poppedOut) {
      popInExtensionSidebar();
    }
    show();
  };
  const preset = getArrangePreset(isOpen, megaMenuDocked && megaMenuOpen);
  // A layout reads as current only while the Assistant shows in it; closed, or in its own window, none does.
  const isLayoutShown = isOpen && !poppedOut;

  /** Whether the shortcut does anything, so a key it ignores keeps its own meaning. */
  const onShortcut = ({ digit, shift }: LayoutShortcut): boolean => {
    if (shift) {
      const shortcutPreset = getArrangeOptions(canDockNavigation).find(
        (option) => PRESET_SHORTCUT_DIGITS[option.value] === digit
      );
      if (shortcutPreset) {
        arrange(shortcutPreset.value, 'shortcut');
      }
      return shortcutPreset !== undefined;
    }
    if (digit === POP_OUT_SHORTCUT_DIGIT) {
      if (poppedOut && isOpen) {
        hide();
        return true;
      }
      if (!canPopOutExtensionSidebar()) {
        return false;
      }
      openInNewWindow();
      return true;
    }
    const shortcutLayout = getLayoutOptions().find((option) => LAYOUT_SHORTCUT_DIGITS[option.value] === digit);
    if (!shortcutLayout) {
      return false;
    }
    // In its own window the Assistant is in none of the page's layouts, so its layout's shortcut brings it back.
    if (isLayoutShown && layout === shortcutLayout.value) {
      hide();
    } else {
      moveTo(shortcutLayout.value, 'shortcut');
    }
    return true;
  };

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
    if (isOpen) {
      closeComponent(assistantComponentId);
    } else {
      openComponent(assistantComponentId);
    }
  };

  return (
    <>
      {canChangeLayout && <LayoutShortcuts onShortcut={onShortcut} />}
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
                      className={cx(
                        styles.item,
                        option.iconTurned && styles.itemIconTurned,
                        isLayoutShown && layout === option.value && styles.itemSelected
                      )}
                      component={getShortcutHint({ digit: LAYOUT_SHORTCUT_DIGITS[option.value], shift: false })}
                      onClick={() => moveTo(option.value, 'chat_menu')}
                    />
                  ))}
                  {(poppedOut || canPopOutExtensionSidebar()) && (
                    <Menu.Item
                      label={t('navigation.assistant-toolbar-button.pop-out', 'Pop out')}
                      ariaLabel={t('navigation.assistant-toolbar-button.pop-out', 'Pop out')}
                      icon="external-link-alt"
                      role="menuitemradio"
                      ariaChecked={poppedOut}
                      className={cx(styles.item, poppedOut && styles.itemSelected)}
                      component={getShortcutHint({ digit: POP_OUT_SHORTCUT_DIGIT, shift: false })}
                      onClick={openInNewWindow}
                    />
                  )}
                </Menu.Group>
                {/* Listed as Move Assistant lists its layouts, each named, so the presets read as choices too. */}
                <Menu.Group label={t('navigation.assistant-toolbar-button.arrange-window', 'Arrange window')}>
                  {getArrangeOptions(canDockNavigation).map((option) => (
                    <Menu.Item
                      key={option.value}
                      label={option.label}
                      ariaLabel={option.label}
                      icon={option.icon}
                      role="menuitemradio"
                      ariaChecked={preset === option.value}
                      className={cx(styles.presetItem, preset === option.value && styles.itemSelected)}
                      component={getShortcutHint({ digit: PRESET_SHORTCUT_DIGITS[option.value], shift: true })}
                      onClick={() => arrange(option.value, 'chat_menu')}
                    />
                  ))}
                </Menu.Group>
              </Menu>
            </div>
          </FloatingFocusManager>
        </FloatingPortal>
      )}
    </>
  );
}

interface LayoutShortcutsProps {
  /** Returns whether the shortcut did anything. */
  onShortcut: (shortcut: LayoutShortcut) => boolean;
}

/** Listens for the layout shortcuts anywhere on the page while the menu can change the layout. */
function LayoutShortcuts({ onShortcut }: LayoutShortcutsProps) {
  useEffect(() => {
    const onKeyDown = (event: globalThis.KeyboardEvent) => {
      const shortcut = readLayoutShortcut(event);
      if (shortcut && onShortcut(shortcut)) {
        event.preventDefault();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onShortcut]);
  return null;
}

interface LayoutOption {
  value: AssistantLayout;
  label: string;
  icon: IconName;
  /** Shows the icon turned a quarter clockwise. */
  iconTurned?: boolean;
}

function getLayoutOptions(): LayoutOption[] {
  return [
    { value: 'left', label: t('navigation.assistant-toolbar-button.left', 'Left'), icon: 'web-section-alt' },
    { value: 'right', label: t('navigation.assistant-toolbar-button.right', 'Right'), icon: 'web-section' },
    // Grafana has no icon with the panel at the bottom; the right one, turned, puts it there in the same glyph.
    {
      value: 'bottom',
      label: t('navigation.assistant-toolbar-button.bottom', 'Bottom'),
      icon: 'web-section',
      iconTurned: true,
    },
    {
      value: 'floating',
      label: t('navigation.assistant-toolbar-button.floating', 'Floating'),
      icon: 'gf-floating-panel',
    },
  ];
}

interface ArrangeOption {
  value: ArrangePreset;
  /** Names what the window shows, left to right. */
  label: string;
  icon: IconName;
}

/**
 * The presets, without the nav one where the nav cannot stay docked. Each keeps one name and icon wherever the
 * Assistant shows: the two that show it leave it where Move Assistant put it.
 */
function getArrangeOptions(canDockNavigation: boolean): ArrangeOption[] {
  return [
    ...(canDockNavigation
      ? [
          {
            value: 'with-navigation' as const,
            label: t('navigation.assistant-toolbar-button.navigation-assistant-page', 'Navigation, Assistant and page'),
            icon: 'window-grid' as const,
          },
        ]
      : []),
    {
      value: 'without-navigation',
      label: t('navigation.assistant-toolbar-button.assistant-page', 'Assistant and page'),
      icon: 'columns',
    },
    {
      value: 'page-only',
      label: t('navigation.assistant-toolbar-button.page-only', 'Page only'),
      icon: 'square-shape',
    },
  ];
}

/**
 * The preset the whole window is arranged in now, if any, wherever the Assistant shows: at most one, as each takes the
 * nav as docked or not.
 */
function getArrangePreset(assistantShown: boolean, navigationDocked: boolean): ArrangePreset | undefined {
  if (!assistantShown) {
    return navigationDocked ? undefined : 'page-only';
  }
  return navigationDocked ? 'with-navigation' : 'without-navigation';
}

/** The layout the Assistant shows in, or, while it is hidden, the one it opens in. */
function useAssistantLayout(): AssistantLayout {
  return useSyncExternalStore(subscribeToExtensionSidebarPresentation, () =>
    getExtensionSidebarPlacement(ASSISTANT_APP_ID)
  );
}

/** An item's shortcut at its end, small and dimmed, lined up down the menu. */
function ShortcutHint({ shortcut }: { shortcut: LayoutShortcut }) {
  const styles = useStyles2(getStyles);
  return (
    <span className={cx(styles.itemEnd, styles.shortcutHint)} aria-hidden>
      {formatLayoutShortcut(shortcut)}
    </span>
  );
}

// `Menu.Item` renders its `component` without props, so each hint is a component of its own, made once.
const shortcutHints = new Map<string, ComponentType>();
function getShortcutHint(shortcut: LayoutShortcut): ComponentType {
  const key = `${shortcut.shift ? 'shift+' : ''}${shortcut.digit}`;
  let Hint = shortcutHints.get(key);
  if (!Hint) {
    Hint = function LayoutShortcutHint() {
      return <ShortcutHint shortcut={shortcut} />;
    };
    shortcutHints.set(key, Hint);
  }
  return Hint;
}

const getStyles = (theme: GrafanaTheme2) => ({
  menu: css({
    zIndex: theme.zIndex.portal,
  }),
  // Room on the right for the shortcut.
  item: css({
    paddingRight: theme.spacing(7),
  }),
  // More room for a preset's shortcut, which adds ⇧, or Shift spelled out.
  presetItem: css({
    paddingRight: theme.spacing(isApplePlatform() ? 8 : 15),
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
  // The item's leading icon: `Menu.Item` lays it out first in its row.
  itemIconTurned: css({
    '& > div > svg:first-child': {
      transform: 'rotate(90deg)',
    },
  }),
  itemEnd: css({
    position: 'absolute',
    right: theme.spacing(1.5),
    top: '50%',
    transform: 'translateY(-50%)',
  }),
  shortcutHint: css({
    ...theme.typography.bodySmall,
    color: theme.colors.text.disabled,
    marginLeft: theme.spacing(0.5),
  }),
});
