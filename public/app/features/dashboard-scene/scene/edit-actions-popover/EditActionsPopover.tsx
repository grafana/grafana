import { css, keyframes } from '@emotion/css';
import {
  autoUpdate,
  type ElementProps,
  flip,
  FloatingFocusManager,
  FloatingPortal,
  offset,
  type OffsetOptions,
  type Placement,
  safePolygon,
  shift,
  useClick,
  useDismiss,
  useFloating,
  useFocus,
  useHover,
  useInteractions,
  useMergeRefs,
} from '@floating-ui/react';
import React, {
  cloneElement,
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useMedia } from 'react-use';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { ElementSelectionContext, Portal, useStyles2, useTheme2 } from '@grafana/ui';

export const WAIT_FOR_MOUSE_REST_DURATION_MS = 225;
/** With `grafana.panelActionsPopover` on, every edit actions popover opens this soon, and without a fade. */
export const PANEL_ACTIONS_POPOVER_REST_DURATION_MS = 150;
const POINTER_EVENTS = ['pointermove', 'pointerdown'] as const;
/** With `grafana.panelActionsPopover` on, every popover overlaps its element's top edge by 8px, 8px in from its side. */
const PANEL_ACTIONS_POPOVER_OFFSET: OffsetOptions = { mainAxis: -8, alignmentAxis: 8 };

interface EditActionsPopoverContextValue {
  closePopover: () => void;
  /** Holds the popover open while something its content opened elsewhere is in use, e.g. a quick-edit card. */
  holdOpen: (hold: boolean) => void;
  /** The element the popover belongs to, e.g. a panel, for placing what its content opens beside it. */
  getReference: () => Element | null;
  /**
   * Answers an `openRequested`: when the content has nothing for it, closes the popover if the request opened it, and
   * leaves it open if it was already open.
   */
  answerOpenRequest: (accepted: boolean) => void;
}

/**
 * Lets popover content close the popover programmatically, e.g. before opening a modal on top of it, or hold it open.
 */
const EditActionsPopoverContext = createContext<EditActionsPopoverContextValue>({
  closePopover: () => {},
  holdOpen: () => {},
  getReference: () => null,
  answerOpenRequest: () => {},
});
export const useEditActionsPopover = () => useContext(EditActionsPopoverContext);

/**
 * Checks whether the device supports fine-pointer hover (mouse/trackpad).
 * Panels use this guard when selection auto-opens the sidebar, preventing
 * a touch tap from opening both the sidebar and popover.
 * With explicit sidebar opening enabled (`grafana.dashboardSidebarExplicitOpen=true`), panels bypass this guard.
 */
export function useHoverPopoverSupported(defaultValue = true) {
  return useMedia('(hover: hover) and (pointer: fine)', defaultValue);
}

type EditActionsPopoverProps = {
  content: React.ReactNode;
  children: React.JSX.Element;
  disabled?: boolean;
  placement?: Placement;
  portalRoot?: () => HTMLElement | undefined;
  zIndex?: number;
  shiftPadding?: () => number | { right: number };
  /** Also shows the popover while element selection is disabled (view mode). */
  showOutsideEditMode?: boolean;
  offset?: OffsetOptions;
  /** Keeps the popover open, e.g. while a menu opened from its content is showing in another portal. */
  keepOpen?: boolean;
  /**
   * Opens the popover on keyboard focus within the reference, closes it on Escape or outside press,
   * and keeps its content in the tab order after the reference.
   */
  keyboardAccessible?: boolean;
  /**
   * Also opens the popover when the reference is tapped on a touch screen. Hover alone only opens it when the browser
   * happens to send compatibility mouse events for the tap.
   */
  openOnTap?: boolean;
  /** Exposes the actions as a labelled toolbar. */
  ariaLabel?: string;
  /** Opens the popover, e.g. for a keyboard shortcut whose request its content answers. */
  openRequested?: boolean;
};

/**
 * By default the popover is displayed only while element selection is enabled (edit mode).
 * Pass `disabled` to turn it off without unmounting children.
 */
export function EditActionsPopover({
  content,
  children,
  disabled = false,
  placement = 'top-start',
  portalRoot,
  zIndex,
  shiftPadding,
  showOutsideEditMode = false,
  offset: offsetOptions,
  keepOpen = false,
  keyboardAccessible = false,
  openOnTap = false,
  ariaLabel,
  openRequested = false,
}: EditActionsPopoverProps) {
  const theme = useTheme2();
  // Read from the client on each render rather than with the hook, so a popover doesn't need an OpenFeatureProvider above it.
  const isActionsPopoverEnabled = getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaPanelActionsPopover, false);
  const styles = useStyles2(getPopoverStyles, isActionsPopoverEnabled);
  const [isOpen, setIsOpen] = useState(false);
  const heldByContentRef = useRef(false);
  // Where the pointer last was while held open, as hover stops reporting once it is ignored.
  const lastPointerTarget = useRef<EventTarget | null>(null);
  const trackPointer = useRef((event: PointerEvent) => {
    lastPointerTarget.current = event.target;
  });

  const isSelectable = Boolean(useContext(ElementSelectionContext)?.enabled);
  const isEnabled = !disabled && (isSelectable || showOutsideEditMode);

  const keepOpenRef = useRef(keepOpen);
  keepOpenRef.current = keepOpen;
  // Hover closes it when the pointer moves to something it opened, which is portaled elsewhere.
  const onOpenChange = useCallback((open: boolean) => {
    if (!open && (keepOpenRef.current || heldByContentRef.current)) {
      return;
    }
    setIsOpen(open);
  }, []);

  const { refs, floatingStyles, context } = useFloating({
    open: isOpen,
    onOpenChange,
    placement,
    middleware: [
      offset(offsetOptions ?? (isActionsPopoverEnabled ? PANEL_ACTIONS_POPOVER_OFFSET : 0)),
      flip({
        mainAxis: false,
        fallbackPlacements: ['top-start', 'top-end'],
      }),
      // Derivable options run when floating-ui computes (popover open), not on every panel render.
      shift(() => ({
        crossAxis: false,
        padding: shiftPadding?.() ?? 0,
      })),
    ],
    whileElementsMounted: autoUpdate,
  });

  const hover = useHover(context, {
    enabled: isEnabled,
    handleClose: safePolygon(),
    // waits until the user’s cursor is at rest over the reference element before opening
    restMs: isActionsPopoverEnabled ? PANEL_ACTIONS_POPOVER_REST_DURATION_MS : WAIT_FOR_MOUSE_REST_DURATION_MS,
  });
  const focusInteraction = useFocus(context, { enabled: isEnabled && keyboardAccessible, visibleOnly: true });
  // Clicking an element in edit mode selects it, which first blurs what has focus, e.g. the panel just clicked. That
  // blur would read as the user leaving, so a popover the pointer is still on stays open. Hover closes it on leaving.
  const focus = useMemo<ElementProps>(() => {
    const { reference } = focusInteraction;
    if (!reference?.onBlur) {
      return focusInteraction;
    }
    const { onBlur } = reference;
    return {
      ...focusInteraction,
      reference: {
        ...reference,
        onBlur: (event: React.FocusEvent<Element>) => {
          if (!event.currentTarget.matches(':hover')) {
            onBlur(event);
          }
        },
      },
    };
  }, [focusInteraction]);
  // Touch only: keyboard opening is handled by useFocus, and the default key handlers would swallow Space and Enter
  // for every control inside the reference.
  const tap = useClick(context, {
    enabled: isEnabled && openOnTap,
    ignoreMouse: true,
    toggle: false,
    keyboardHandlers: false,
  });
  const dismiss = useDismiss(context, { enabled: isEnabled && (keyboardAccessible || openOnTap) });
  const { getReferenceProps, getFloatingProps } = useInteractions([hover, focus, tap, dismiss]);
  // A reference can stop pointerdown from bubbling, as a panel's header does to start a drag or a selection. The
  // interactions then never learn the pointer type, and a mouse click counts as a tap that opens the popover for good,
  // so it would not close when the pointer leaves. Passing pointerdown on during capture tells them the type.
  const { onPointerDown: onPointerDownForType } = getReferenceProps();
  const onPointerDownCapture = (event: React.PointerEvent) => {
    children.props.onPointerDownCapture?.(event);
    if (typeof onPointerDownForType === 'function') {
      onPointerDownForType(event);
    }
  };
  // Keep a ref already set on the child (e.g. DashboardGridItem.containerRef).
  const mergedRef = useMergeRefs([refs.setReference, children.props.ref]);

  // Once a menu opened from the popover closes, close the popover too unless it is still in use.
  const wasKeptOpenRef = useRef(keepOpen);
  useEffect(() => {
    const wasKeptOpen = wasKeptOpenRef.current;
    wasKeptOpenRef.current = keepOpen;
    if (!wasKeptOpen || keepOpen || !isOpen) {
      return;
    }
    const isInUse = [refs.domReference.current, refs.floating.current].some(
      (element) => element?.matches(':hover') || element?.contains(document.activeElement)
    );
    if (!isInUse) {
      // Hover and focus live in the DOM, so they can only be read here, once the menu has closed.
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setIsOpen(false);
    }
  }, [keepOpen, isOpen, refs]);

  const openedForRequest = useRef(false);
  useEffect(() => {
    if (openRequested && isEnabled && !isOpen) {
      openedForRequest.current = true;
      // A request comes from outside the popover, e.g. a keyboard shortcut, so it can only be followed here.
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setIsOpen(true);
    }
  }, [openRequested, isEnabled, isOpen]);

  // Closes the popover once the pointer next moves, if it moves outside, after being released while the pointer was
  // elsewhere.
  const closeIfPointerOutside = useRef<((event: PointerEvent) => void) | null>(null);

  const popoverContextValue = useMemo(() => {
    const isInside = (target: EventTarget | null) =>
      target instanceof Node &&
      Boolean(refs.domReference.current?.contains(target) || refs.floating.current?.contains(target));
    const cancelPendingClose = () => {
      const listener = closeIfPointerOutside.current;
      if (listener) {
        POINTER_EVENTS.forEach((type) => window.removeEventListener(type, listener, { capture: true }));
        closeIfPointerOutside.current = null;
      }
    };

    return {
      closePopover: () => setIsOpen(false),
      holdOpen: (hold: boolean) => {
        if (hold === heldByContentRef.current) {
          return;
        }
        heldByContentRef.current = hold;
        cancelPendingClose();
        if (hold) {
          lastPointerTarget.current = null;
          POINTER_EVENTS.forEach((type) =>
            window.addEventListener(type, trackPointer.current, { capture: true, passive: true })
          );
          return;
        }
        POINTER_EVENTS.forEach((type) => window.removeEventListener(type, trackPointer.current, { capture: true }));
        const target = lastPointerTarget.current;
        if (!target || isInside(target)) {
          return;
        }
        // The pointer left while held open, e.g. onto a card the content opened, and hover will not report leaving
        // again. Closing now would also take the focus that the content is returning into the popover, e.g. to the
        // button that opened the card, so wait for the pointer to move.
        const listener = (event: PointerEvent) => {
          cancelPendingClose();
          if (!isInside(event.target)) {
            setIsOpen(false);
          }
        };
        closeIfPointerOutside.current = listener;
        POINTER_EVENTS.forEach((type) => window.addEventListener(type, listener, { capture: true, passive: true }));
      },
      getReference: () => (refs.domReference.current instanceof Element ? refs.domReference.current : null),
      answerOpenRequest: (accepted: boolean) => {
        if (!accepted && openedForRequest.current) {
          setIsOpen(false);
        }
        openedForRequest.current = false;
      },
    };
  }, [refs]);

  useEffect(() => {
    const listener = trackPointer.current;
    return () => {
      POINTER_EVENTS.forEach((type) => window.removeEventListener(type, listener, { capture: true }));
      const pending = closeIfPointerOutside.current;
      if (pending) {
        POINTER_EVENTS.forEach((type) => window.removeEventListener(type, pending, { capture: true }));
      }
    };
  }, []);

  const floating = (
    <div
      ref={refs.setFloating}
      style={keyboardAccessible ? { ...floatingStyles, zIndex: zIndex ?? theme.zIndex.portal } : floatingStyles}
      className={isActionsPopoverEnabled ? undefined : styles.popover}
      data-testid={selectors.components.EditActionsPopover.container}
      {...getFloatingProps({ id: context.floatingId })}
    >
      <EditActionsPopoverContext.Provider value={popoverContextValue}>
        {/* Stops pointerdown from all actions reaching ancestors, e.g. to prevent an element selection.
        It cannot live on the icon buttons because their wrapping Tooltip overrides their pointerdown handlers */}
        <div
          className={styles.actions}
          onPointerDown={(e: React.PointerEvent) => e.stopPropagation()}
          role={ariaLabel ? 'toolbar' : undefined}
          aria-label={ariaLabel}
        >
          {content}
        </div>
      </EditActionsPopoverContext.Provider>
    </div>
  );

  const showPopover = isEnabled && isOpen && content;

  return (
    <>
      {cloneElement(children, {
        // Passing the child's own props lets the interaction handlers chain with, not replace, its handlers.
        ...getReferenceProps({ ...children.props, ref: mergedRef, onPointerDownCapture }),
        'data-edit-actions-id': context.floatingId,
      })}
      {showPopover && keyboardAccessible && (
        // FloatingPortal keeps the portalled content in the tab order right after the reference.
        <FloatingPortal root={portalRoot?.()}>
          {/* Closing with focus inside, e.g. via Escape, returns focus to the reference. Hover closes don't move focus. */}
          <FloatingFocusManager context={context} modal={false} initialFocus={-1} returnFocus>
            {floating}
          </FloatingFocusManager>
        </FloatingPortal>
      )}
      {showPopover && !keyboardAccessible && (
        <Portal root={portalRoot?.()} zIndex={zIndex ?? theme.zIndex.portal}>
          {floating}
        </Portal>
      )}
    </>
  );
}

const getPopoverStyles = (theme: GrafanaTheme2, isActionsPopoverEnabled: boolean) => ({
  popover: css({
    [theme.transitions.handleMotion('no-preference')]: {
      animationName: keyframes({
        from: { opacity: 0 },
        to: { opacity: 1 },
      }),
      animationDuration: `${theme.transitions.duration.enteringScreen}ms`,
      animationTimingFunction: theme.transitions.easing.easeOut,
      animationFillMode: 'forwards',
    },
    [theme.transitions.handleMotion('reduce')]: {
      opacity: 1, // skip animation for reduced motion
    },
  }),
  actions: css({
    display: 'flex',
    justifyContent: 'space-evenly',
    alignItems: 'center',
    gap: theme.spacing(isActionsPopoverEnabled ? 1 : 0.75),
    padding: theme.spacing(isActionsPopoverEnabled ? 1 : 0.5, 1),
    borderRadius: theme.shape.radius.default,
    backgroundColor: theme.components.dropdown.background,
    border: `1px solid ${theme.colors.border.weak}`,
    boxShadow: theme.shadows.z2,
    position: 'relative',
    // With `grafana.panelActionsPopover` on, the popover offset alone sets the overlap with the element's top edge.
    top: isActionsPopoverEnabled ? 0 : '2px',
  }),
});
