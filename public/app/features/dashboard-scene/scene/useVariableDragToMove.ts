import { type PointerEvent as ReactPointerEvent, useCallback, useEffect, useRef } from 'react';

import { type SceneVariable } from '@grafana/scenes';

import { isMovableVariable } from '../actions/variable/moveVariable';
import { getDashboardSceneFor, getLayoutOrchestratorFor } from '../utils/utils';

import { isFullDashboardEditing } from './types/dashboard';

const DRAG_THRESHOLD_PX = 5;

/** Class marking a variable's own label as its drag handle. Picker internals (options, switches) also use labels. */
export const VARIABLE_DRAG_HANDLE_CLASS = 'dashboard-variable-drag-handle';

/**
 * Lets a variable control be dragged by its label onto a row, tab or the dashboard to move the variable there.
 * Small pointer movements stay clicks, so selecting the variable and focusing its picker keep working.
 */
export function useVariableDragToMove(variable: SceneVariable) {
  const cleanupRef = useRef<(() => void) | null>(null);

  useEffect(() => () => cleanupRef.current?.(), []);

  return useCallback(
    (evt: ReactPointerEvent) => {
      if (
        evt.button !== 0 ||
        !(evt.target instanceof Element) ||
        !evt.target.closest(`.${VARIABLE_DRAG_HANDLE_CLASS}`)
      ) {
        return;
      }
      if (!isMovableVariable(variable) || !isFullDashboardEditing(getDashboardSceneFor(variable).state)) {
        return;
      }

      const startX = evt.clientX;
      const startY = evt.clientY;

      const onMove = (moveEvt: PointerEvent) => {
        if (Math.hypot(moveEvt.clientX - startX, moveEvt.clientY - startY) < DRAG_THRESHOLD_PX) {
          return;
        }
        cleanup();
        getLayoutOrchestratorFor(variable)?.startDraggingVariable(variable);
      };

      const cleanup = () => {
        document.body.removeEventListener('pointermove', onMove, true);
        document.body.removeEventListener('pointerup', cleanup, true);
        // Touch and pen presses end in pointercancel when the browser takes over to scroll.
        document.body.removeEventListener('pointercancel', cleanup, true);
        cleanupRef.current = null;
      };

      cleanupRef.current?.();
      cleanupRef.current = cleanup;
      document.body.addEventListener('pointermove', onMove, true);
      document.body.addEventListener('pointerup', cleanup, true);
      document.body.addEventListener('pointercancel', cleanup, true);
    },
    [variable]
  );
}
