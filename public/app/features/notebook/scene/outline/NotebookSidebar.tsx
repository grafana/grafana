import { css } from '@emotion/css';
import { useCallback, useState } from 'react';
import { useMedia } from 'react-use';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { Sidebar, useSidebar, useStyles2, useTheme2 } from '@grafana/ui';

import { CommentsPanelSlot, useCommentsPanelAvailable } from '../../../comments/CommentsExtension';
import { NotebookCreatePageButton } from '../../export/NotebookCreatePageButton';
import { type NotebookScene } from '../NotebookScene';

import { NotebookOutline } from './NotebookOutline';

interface Props {
  scene: NotebookScene;
  /** Height of everything sticky above the document — the app header plus the controls row. */
  stickyTop: number;
  /**
   * Height of chrome above the document that scrolls away rather than sticks. The rail only meets
   * `stickyTop` once the page has scrolled past it, so until then it has that much less viewport.
   */
  scrollingChromeHeight?: number;
}

/**
 * The same right-hand sidebar the dashboard has, holding the same content outline pane.
 *
 * The Sidebar positions itself absolutely inside its parent and expects that parent to stay in view,
 * which the dashboard gets by scrolling inside its own container. A notebook scrolls the page itself,
 * so the parent here is a sticky rail one viewport tall, sized to the space useSidebar reserves.
 */
export function NotebookSidebar({ scene, stickyTop, scrollingChromeHeight = 0 }: Props) {
  const styles = useStyles2(getStyles);
  const theme = useTheme2();
  const isMobile = useMedia(`(max-width: ${theme.breakpoints.values.sm}px)`);

  const [openPane, setOpenPane] = useState<'outline' | 'comments' | undefined>();
  const isOutlineOpen = openPane === 'outline';
  const isCommentsOpen = openPane === 'comments';
  const commentsAvailable = useCommentsPanelAvailable();
  const closePane = useCallback(() => setOpenPane(undefined), []);
  // Held here rather than in the pane, which unmounts whenever it closes.
  const [collapsedState, setCollapsedState] = useState<Record<string, boolean>>({});

  const sidebarContext = useSidebar({
    hasOpenPane: isOutlineOpen || (isCommentsOpen && commentsAvailable),
    contentMargin: 1,
    position: 'right',
    persistenceKey: 'notebook',
    defaultToDocked: true,
    onClosePane: closePane,
    onClickAway: () => {
      if (!isCommentsOpen) {
        closePane();
      }
    },
    defaultIsHidden: isMobile,
  });

  return (
    <div
      className={styles.rail}
      style={{
        top: stickyTop,
        height: `calc(100vh - ${stickyTop + scrollingChromeHeight}px)`,
        width: sidebarContext.outerWrapperProps.style?.paddingRight,
      }}
    >
      <Sidebar contextValue={sidebarContext}>
        {isCommentsOpen && commentsAvailable && (
          <Sidebar.OpenPane>
            <CommentsPanelSlot onClose={closePane} />
          </Sidebar.OpenPane>
        )}
        {isOutlineOpen && (
          <Sidebar.OpenPane>
            <NotebookOutline
              scene={scene}
              stickyTop={stickyTop}
              collapsedState={collapsedState}
              onToggleCollapse={(id, isCollapsed) => setCollapsedState((prev) => ({ ...prev, [id]: isCollapsed }))}
            />
          </Sidebar.OpenPane>
        )}
        <Sidebar.Toolbar>
          <div className={styles.viewGroup}>
            {scene.state.uid && (
              <NotebookCreatePageButton
                uid={scene.state.uid}
                getSpec={async () => scene.autosave.getSpecAsSaved()}
                flushPendingChanges={() => scene.autosave.awaitPendingSave()}
              />
            )}
            <Sidebar.Button
              icon="list-ui-alt"
              onClick={() => setOpenPane(isOutlineOpen ? undefined : 'outline')}
              title={t('notebook.sidebar.outline.title', 'Outline')}
              tooltip={t('notebook.sidebar.outline.tooltip', 'Content outline')}
              data-testid={selectors.pages.Notebooks.Item.outlineButton}
              active={isOutlineOpen}
            />
            {commentsAvailable && (
              <Sidebar.Button
                icon="comment-alt-message"
                onClick={() => setOpenPane(isCommentsOpen ? undefined : 'comments')}
                title={t('notebook.sidebar.comments.title', 'Comments')}
                tooltip={t('notebook.sidebar.comments.tooltip', 'Comments')}
                data-testid={selectors.pages.Notebooks.Item.commentsButton}
                active={isCommentsOpen}
              />
            )}
            <Sidebar.Divider />
            <Sidebar.Button
              icon="arrow-to-right"
              onClick={(event) => {
                setOpenPane(undefined);
                sidebarContext.setIsHidden(true);
                event.currentTarget.blur();
              }}
              title={t('grafana-ui.sidebar.hide', 'Hide')}
              data-testid={selectors.components.Sidebar.showHideToggle}
            />
          </div>
        </Sidebar.Toolbar>
      </Sidebar>
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  rail: css({
    position: 'sticky',
    alignSelf: 'flex-start',
    flexShrink: 0,
    // A sticky rail is its own stacking context, so the Sidebar's z-index inside it counts for nothing out here:
    // without this, the comment boxes (just under the navbar's level) float over an open pane.
    zIndex: theme.zIndex.navbarFixed,
    '@media print': {
      display: 'none',
    },
  }),
  // Same as the view group in DashboardSidebarRenderer, which is where the toolbar's top inset comes from.
  viewGroup: css({
    width: '100%',
    display: 'flex',
    flexDirection: 'column',
    alignItems: 'center',
    gap: theme.spacing(2),
    paddingTop: theme.spacing(1),
  }),
});
