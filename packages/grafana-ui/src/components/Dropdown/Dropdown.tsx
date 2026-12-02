import { css } from '@emotion/css';
import {
  FloatingFocusManager,
  autoUpdate,
  offset as floatingUIOffset,
  useClick,
  useFloating,
  useInteractions,
  useMergeRefs,
} from '@floating-ui/react';
import { useCallback, useEffect, useRef, useState } from 'react';
import * as React from 'react';
import { CSSTransition } from 'react-transition-group';

import { type GrafanaTheme2 } from '@grafana/data';

import { useStyles2 } from '../../themes/ThemeContext';
import { getPositioningMiddleware } from '../../utils/floating';
import { renderOrCallToRender } from '../../utils/reactUtils';
import { getPlacement } from '../../utils/tooltipUtils';
import { useMenuDismiss } from '../ContextMenu/useMenuDismiss';
import { Portal } from '../Portal/Portal';
import { type TooltipPlacement } from '../Tooltip/types';

export interface Props {
  overlay: React.ReactElement | (() => React.ReactElement);
  placement?: TooltipPlacement;
  children: React.ReactElement<Record<string, unknown> & { ref?: React.Ref<Element> }>;
  root?: HTMLElement;
  /** Position against this element while keeping interactions and focus on the trigger. */
  positioningReference?: HTMLElement | null;
  /** Amount in pixels to nudge the dropdown vertically and horizontally, respectively. */
  offset?: [number, number];
  /** Close when a scrollable ancestor is scrolled. */
  dismissOnScroll?: boolean;
  onVisibleChange?: (state: boolean) => void;
}

/**
 * Hook up a menu or other overlay to any trigger.
 *
 * https://developers.grafana.com/ui/latest/index.html?path=/docs/overlays-dropdown--docs
 */
export const Dropdown = React.memo(
  ({
    children,
    overlay,
    placement,
    offset,
    root,
    positioningReference,
    onVisibleChange,
    dismissOnScroll = false,
  }: Props) => {
    const [show, setShow] = useState(false);
    const transitionRef = useRef(null);
    const floatingUIPlacement = getPlacement(placement);

    const handleOpenChange = useCallback(
      (newState: boolean) => {
        setShow(newState);
        onVisibleChange?.(newState);
      },
      [onVisibleChange]
    );

    // the order of middleware is important!
    const middleware = [
      floatingUIOffset({
        mainAxis: offset?.[0] ?? 8,
        crossAxis: offset?.[1] ?? 0,
      }),
      ...getPositioningMiddleware(floatingUIPlacement),
    ];

    const { context, refs, floatingStyles } = useFloating({
      open: show,
      placement: floatingUIPlacement,
      onOpenChange: handleOpenChange,
      middleware,
      whileElementsMounted: autoUpdate,
    });

    useEffect(() => {
      if (positioningReference) {
        refs.setPositionReference(positioningReference);
        return () => refs.setPositionReference(refs.domReference.current);
      }
      return;
    }, [refs, positioningReference]);

    const click = useClick(context);
    const dismiss = useMenuDismiss(context, { ancestorScroll: dismissOnScroll });
    const { getReferenceProps, getFloatingProps } = useInteractions([dismiss, click]);
    const referenceRef = useMergeRefs([refs.setReference, children.props.ref]);

    const animationDuration = 150;
    const side = context.placement.split('-')[0];
    const sideways = side === 'left' || side === 'right';
    const animationStyles = useStyles2(getStyles, animationDuration, sideways);

    const onOverlayClicked = () => {
      handleOpenChange(false);
    };

    const handleKeys = (event: React.KeyboardEvent) => {
      if (event.key === 'Tab') {
        handleOpenChange(false);
      }
    };

    return (
      <>
        {React.cloneElement(children, {
          ref: referenceRef,
          ...getReferenceProps(),
          'aria-expanded': show,
        })}
        {show && (
          <Portal root={root}>
            <FloatingFocusManager context={context}>
              {/*
              this is handling bubbled events from the inner overlay
              see https://github.com/jsx-eslint/eslint-plugin-jsx-a11y/blob/main/docs/rules/no-static-element-interactions.md#case-the-event-handler-is-only-being-used-to-capture-bubbled-events
            */}
              {/* eslint-disable-next-line jsx-a11y/no-static-element-interactions, jsx-a11y/click-events-have-key-events */}
              <div
                ref={refs.setFloating}
                style={floatingStyles}
                onClick={onOverlayClicked}
                onKeyDown={handleKeys}
                {...getFloatingProps()}
              >
                <CSSTransition
                  nodeRef={transitionRef}
                  appear={true}
                  in={true}
                  timeout={{ appear: animationDuration, exit: 0, enter: 0 }}
                  classNames={animationStyles}
                >
                  <div
                    ref={transitionRef}
                    // The menu grows from the edge it is attached to: one above its trigger rises from below, and one
                    // beside it opens sideways
                    style={{ transformOrigin: ATTACHED_EDGE[side] }}
                  >
                    {renderOrCallToRender(overlay, {})}
                  </div>
                </CSSTransition>
              </div>
            </FloatingFocusManager>
          </Portal>
        )}
      </>
    );
  }
);

Dropdown.displayName = 'Dropdown';

const ATTACHED_EDGE: Record<string, string> = { top: 'bottom', bottom: 'top', left: 'right', right: 'left' };

const getStyles = (theme: GrafanaTheme2, duration: number, sideways: boolean) => {
  const scale = (value: number) => (sideways ? `scaleX(${value})` : `scaleY(${value})`);

  return {
    appear: css({
      opacity: '0',
      position: 'relative',
      [theme.transitions.handleMotion('no-preference')]: {
        transform: scale(0.5),
      },
    }),
    appearActive: css({
      opacity: '1',
      [theme.transitions.handleMotion('no-preference')]: {
        transform: scale(1),
        transition: `transform ${duration}ms cubic-bezier(0.2, 0, 0.2, 1), opacity ${duration}ms cubic-bezier(0.2, 0, 0.2, 1)`,
      },
    }),
  };
};
