import { css } from '@emotion/css';
import { debounce } from 'lodash';
import { type KeyboardEvent, type PointerEvent, useEffect, useEffectEvent, useId, useMemo, useRef } from 'react';
import { useWindowSize } from 'react-use';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { reportInteraction } from '@grafana/runtime';
import { useStyles2 } from '@grafana/ui';

import {
  clampMenuWidth,
  DEFAULT_MENU_WIDTH,
  getMaxMenuWidth,
  MENU_WIDTH_VARIABLE,
  MIN_MENU_WIDTH,
  toCssWidth,
} from './menuWidth';
import { getNavExperimentPayload } from './navExperiment';

const KEY_STEP = 16;
const KEY_STEP_LARGE = 64;
const KEY_SETTLE_DELAY = 500;
const RESIZING_ATTRIBUTE = 'data-mega-menu-resizing';

interface Props {
  /** The saved width, which the window can hold below what it says. */
  width: number;
  /** The id of the menu it resizes. */
  controls: string;
  /** Without `persist`, the width is only shown, not saved. */
  onWidthChange: (width: number, persist?: boolean) => void;
}

interface Drag {
  pointerId: number;
  startX: number;
  startWidth: number;
  width: number;
  /** The width the document had when the drag began, which a cancelled drag goes back to. */
  startVariable: string;
  stopListening: () => void;
}

/**
 * The menu's right edge, which resizes its width. A drag writes the width to the document as it goes and saves it
 * on release, so the app doesn't render for every move; Escape cancels it. Arrow keys step it, and save once they
 * pause; Home or a double-click goes back to the default.
 */
export function MegaMenuResizeHandle({ width: savedWidth, controls, onWidthChange }: Props) {
  const styles = useStyles2(getStyles);
  const { width: viewportWidth } = useWindowSize();
  const maxWidth = getMaxMenuWidth(viewportWidth);
  const width = Math.min(savedWidth, maxWidth);
  const withinWindow = (next: number) => Math.min(clampMenuWidth(next), maxWidth);
  const hintId = useId();
  const drag = useRef<Drag | null>(null);

  // Keys repeat, so the width shows at once and is saved and reported when they pause.
  const settleKeyboardWidth = useMemo(
    () =>
      debounce((next: number) => {
        onWidthChange(next);
        reportInteraction('grafana_mega_menu_resized', {
          method: 'keyboard',
          width: next,
          ...getNavExperimentPayload(),
        });
      }, KEY_SETTLE_DELAY),
    [onWidthChange]
  );

  const commit = (next: number, method: 'drag' | 'reset') => {
    // A key press still waiting to save would overwrite this width.
    settleKeyboardWidth.cancel();
    onWidthChange(next);
    reportInteraction('grafana_mega_menu_resized', { method, width: next, ...getNavExperimentPayload() });
  };

  const endDrag = (active: Drag) => {
    active.stopListening();
    drag.current = null;
    document.documentElement.removeAttribute(RESIZING_ATTRIBUTE);
  };

  const cancelDrag = (active: Drag) => {
    endDrag(active);
    if (active.startVariable) {
      document.documentElement.style.setProperty(MENU_WIDTH_VARIABLE, active.startVariable);
    } else {
      document.documentElement.style.removeProperty(MENU_WIDTH_VARIABLE);
    }
  };

  // The menu can close under a drag, for example with Escape, and unmount the handle.
  const cancelActiveDrag = useEffectEvent(() => {
    if (drag.current) {
      cancelDrag(drag.current);
    }
  });
  useEffect(
    () => () => {
      cancelActiveDrag();
      settleKeyboardWidth.flush();
    },
    [settleKeyboardWidth]
  );

  const onPointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) {
      return;
    }
    event.preventDefault();
    event.currentTarget.setPointerCapture?.(event.pointerId);
    const onEscape = (keyEvent: globalThis.KeyboardEvent) => {
      if (keyEvent.key === 'Escape' && drag.current) {
        keyEvent.stopPropagation();
        cancelDrag(drag.current);
      }
    };
    document.addEventListener('keydown', onEscape, true);
    drag.current = {
      pointerId: event.pointerId,
      startX: event.clientX,
      startWidth: width,
      width,
      startVariable: document.documentElement.style.getPropertyValue(MENU_WIDTH_VARIABLE),
      stopListening: () => document.removeEventListener('keydown', onEscape, true),
    };
    document.documentElement.setAttribute(RESIZING_ATTRIBUTE, '');
  };

  const onPointerMove = (event: PointerEvent<HTMLDivElement>) => {
    const active = drag.current;
    if (!active || active.pointerId !== event.pointerId) {
      return;
    }
    active.width = withinWindow(active.startWidth + (event.clientX - active.startX));
    document.documentElement.style.setProperty(MENU_WIDTH_VARIABLE, toCssWidth(active.width));
  };

  const onPointerEnd = (event: PointerEvent<HTMLDivElement>) => {
    const active = drag.current;
    if (!active || active.pointerId !== event.pointerId) {
      return;
    }
    event.currentTarget.releasePointerCapture?.(event.pointerId);
    endDrag(active);
    if (active.width !== active.startWidth) {
      commit(active.width, 'drag');
    }
  };

  const reset = () => {
    commit(DEFAULT_MENU_WIDTH, 'reset');
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const step = event.shiftKey ? KEY_STEP_LARGE : KEY_STEP;
    if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
      event.preventDefault();
      const next = withinWindow(width + (event.key === 'ArrowRight' ? step : -step));
      // A press that changes nothing visible, at the window's limit, must not save the limited width over the saved one.
      if (next !== width) {
        onWidthChange(next, false);
        settleKeyboardWidth(next);
      }
    } else if (event.key === 'Home') {
      event.preventDefault();
      reset();
    }
  };

  return (
    <>
      {/* Read out with the handle, since the keys can't be seen. */}
      <span id={hintId} hidden>
        {t(
          'navigation.megamenu.resize-hint',
          'Use the left and right arrow keys to resize. Hold Shift for larger steps. Press Home to reset.'
        )}
      </span>
      {/* eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- a focusable separator is the ARIA window splitter pattern */}
      <div
        role="separator"
        // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- as above
        tabIndex={0}
        aria-orientation="vertical"
        aria-controls={controls}
        aria-label={t('navigation.megamenu.resize', 'Resize menu')}
        aria-valuenow={width}
        aria-valuetext={t('navigation.megamenu.resize-value', '{{width}} pixels wide', { width })}
        aria-keyshortcuts="ArrowLeft ArrowRight Shift+ArrowLeft Shift+ArrowRight Home"
        aria-describedby={hintId}
        aria-valuemin={MIN_MENU_WIDTH}
        aria-valuemax={maxWidth}
        className={styles.handle}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerEnd}
        onPointerCancel={onPointerEnd}
        onDoubleClick={reset}
        onKeyDown={onKeyDown}
        onBlur={settleKeyboardWidth.flush}
        data-testid={selectors.components.NavMenu.resizeHandle}
      />
    </>
  );
}

const getStyles = (theme: GrafanaTheme2) => {
  const hitArea = theme.spacing(0.5);
  // A line over the page's left border that brightens towards the middle of the edge and fades out at both ends.
  const highlight = (color: string) => `linear-gradient(to bottom, transparent, ${color} 50%, transparent)`;
  return {
    // Straddles the menu's right edge, full height. The line shows faintly while the pointer is over the menu, and
    // in full on the handle itself, with focus, or while dragging.
    handle: css({
      position: 'absolute',
      top: 0,
      bottom: 0,
      right: `calc(${hitArea} / -2)`,
      width: hitArea,
      zIndex: 3,
      cursor: 'col-resize',
      touchAction: 'none',
      // Below this the menu is not resizable.
      [theme.breakpoints.down('md')]: {
        display: 'none',
      },
      '&::after': {
        content: '""',
        position: 'absolute',
        top: 0,
        bottom: 0,
        left: 'calc(50% - 0.5px)',
        width: '1px',
        background: highlight(theme.colors.border.strong),
        opacity: 0,
        [theme.transitions.handleMotion('no-preference')]: {
          transition: theme.transitions.create(['opacity'], { duration: theme.transitions.duration.shortest }),
        },
      },
      ':hover > &::after': {
        opacity: 0.6,
      },
      '&:hover::after': {
        background: highlight(theme.colors.primary.border),
        opacity: 1,
      },
      '&:focus-visible': {
        // The solid line is the focus indicator. The transparent outline stays invisible, except in
        // forced-colors mode, where backgrounds are overridden and the outline is drawn instead.
        outline: '2px solid transparent',
        '&::after': {
          background: theme.colors.primary.border,
          opacity: 1,
        },
      },
      [`html[${RESIZING_ATTRIBUTE}] &::after`]: {
        background: highlight(theme.colors.primary.border),
        opacity: 1,
      },
    }),
  };
};
