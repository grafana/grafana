import { css, cx } from '@emotion/css';
import { useLayoutEffect, useRef } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { useFlagGrafanaVisualDesignRefresh } from '@grafana/runtime/internal';
import { useStyles2 } from '@grafana/ui';
import { getInternalRadius } from '@grafana/ui/internal';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { KioskMode } from 'app/types/dashboard';

import { NotebookToolbar } from '../toolbar/NotebookToolbar';

import { NotebookEditHistoryControls } from './NotebookEditHistoryControls';
import { useNotebookEmbedHostConfig } from './NotebookEmbeddedContext';
import { NotebookSaveStatus } from './NotebookSaveStatus';
import { type NotebookScene } from './NotebookScene';
import { useNotebookSidebar } from './NotebookSidebarContext';

interface Props {
  model: NotebookScene;
  /**
   * Height of the fixed chrome above the row, or 0 where there is none. A prop rather than context
   * or scene state because one scene can be mounted under the app header and in a host without one
   * at the same time; a prop is per-mount by construction.
   */
  stickyOffset: number;
  /** Reports the row's rendered height, for anything else sticky that has to sit below it. */
  onHeightChange?: (height: number) => void;
}

/**
 * Rendered by each surface that wants it rather than by the scene, so the PDF capture route can
 * simply leave it out. Kiosk mode stays here: it is a property of the display, not of the
 * surface.
 */
export function NotebookSceneControls({ model, stickyOffset, onHeightChange }: Props) {
  const controlsRef = useRef<HTMLDivElement>(null);
  const visualRefreshEnabled = useFlagGrafanaVisualDesignRefresh();
  const styles = useStyles2(getStyles);
  const { timePicker, refreshPicker, isEditing, uid } = model.useState();
  const { chrome } = useGrafana();
  const { kioskMode } = chrome.useState();
  // A display someone has put a notebook on: everything you would act on goes away — save status,
  // undo/redo, and the toolbar below — but the time controls stay, since a live display may well
  // want the range visible.
  const isKioskFull = kioskMode === KioskMode.Full;

  const hostConfig = useNotebookEmbedHostConfig();
  const sidebar = useNotebookSidebar();
  const replacedBySidebar = Boolean(sidebar?.belowTitle);
  const usesCanvasBackground = hostConfig.embedded || !visualRefreshEnabled;

  // offsetHeight rather than the observer's contentRect, which leaves out the row's own padding.
  useLayoutEffect(() => {
    const node = controlsRef.current;
    if (!node || !onHeightChange) {
      return;
    }
    // Report the initial height synchronously so consumers (the sticky-top CSS variable) are correct
    // before any passive effect — such as restoring a url fragment — scrolls the page.
    onHeightChange(node.offsetHeight);
    const observer = new ResizeObserver(() => onHeightChange(node.offsetHeight));
    observer.observe(node);
    return () => observer.disconnect();
  }, [onHeightChange]);

  // The sidebar shows a compact row of its own under the title instead.
  if (replacedBySidebar) {
    return null;
  }

  return (
    <div
      ref={controlsRef}
      className={cx(
        styles.controls,
        usesCanvasBackground ? styles.controlsCanvasBackground : styles.controlsPageBackground,
        visualRefreshEnabled && !hostConfig.embedded && styles.controlsRoundedCorners
      )}
      style={{ top: stickyOffset, background: hostConfig.controlsBackground }}
      data-testid={selectors.pages.Notebooks.Item.controls}
    >
      {!isKioskFull && (
        <>
          {/* Not gated on edit mode: the assistant writes without entering it, and a failed save has
              to be visible and retryable there too. The status says nothing until there is something to
              report. While editing it keeps its space, so the undo and redo buttons do not move. */}
          <NotebookSaveStatus autosave={model.autosave} reserveSpace={isEditing} />
          {isEditing && <NotebookEditHistoryControls history={model.editHistory} />}
        </>
      )}
      <timePicker.Component model={timePicker} />
      <refreshPicker.Component model={refreshPicker} />
      {/* The toolbar checks nothing about kiosk itself — it is chrome, so the row simply does not
          render it on a kiosk display. */}
      {!isKioskFull && !sidebar?.hideToolbar && <NotebookToolbar uid={uid} scene={model} />}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  controls: css({
    display: 'flex',
    alignItems: 'center',
    // `safe`, because a plain flex-end row overflows to the left, over the docked nav.
    justifyContent: 'safe flex-end',
    flexWrap: 'wrap',
    gap: theme.spacing(1),
    padding: theme.spacing(1, 2),
    // Only from md up: on a narrow viewport the row is a large share of the screen, so the dashboard lets
    // it scroll away rather than eat the reading area, and this follows suit.
    [theme.breakpoints.up('md')]: {
      position: 'sticky',
      // Above the docked sidebar, or the time picker's popover opens behind it. Same reasoning and same
      // token the dashboard's controls chrome uses.
      zIndex: theme.zIndex.sidemenu,
    },
  }),
  controlsCanvasBackground: css({
    background: theme.colors.background.canvas,
  }),
  controlsPageBackground: css({
    background: theme.colors.background.page,
  }),
  // The row's opaque background would otherwise paint square over the corners of the Page wrapper.
  // Matches the radii the dashboard's controls chrome takes from the same parent.
  controlsRoundedCorners: css({
    borderTopLeftRadius: getInternalRadius(theme, 0, { parentBorderRadius: 'lg' }),
    borderTopRightRadius: getInternalRadius(theme, 0, { parentBorderRadius: 'lg' }),
  }),
});
