import { css, cx } from '@emotion/css';
import { type DraggableStateSnapshot } from '@hello-pangea/dnd';
import { useMemo } from 'react';
import { useLocation } from 'react-router-dom-v5-compat';

import { type GrafanaTheme2, locationUtil, textUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { type SceneComponentProps, useSceneObjectState } from '@grafana/scenes';
import { Icon, Tab, TabContent, Tooltip, useElementSelection, usePointerDistance, useStyles2 } from '@grafana/ui';
import { useDragAndDrop } from '@grafana/ui/internal';
import { canArrangeLayout, isFullDashboardEditing } from 'app/features/dashboard-scene/scene/types/dashboard';

import { useIsConditionallyHidden } from '../../conditional-rendering/hooks/useIsConditionallyHidden';
import { useSoloPanelContext } from '../../solo/SoloPanelContext';
import { isRepeatCloneOrChildOf } from '../../utils/clone';
import { getDashboardSceneFor, interpolateSectionTitle, useDashboardState } from '../../utils/utils';
import { DashboardControlsExtensionPoint } from '../DashboardControlsExtensionPoint';
import { SectionControlsRow } from '../SectionAnnotationControls';
import { SectionEditActionsWrapper } from '../edit-actions-popover/SectionEditActions';
import { LayoutModeIndicator } from '../layouts-shared/LayoutModeIndicator';
import { mapIdToGridLayoutType } from '../layouts-shared/utils';
import { DASHBOARD_DROP_TARGET_KEY_ATTR } from '../types/DashboardDropTarget';

import { type TabItem } from './TabItem';

export function TabItemRenderer({ model }: SceneComponentProps<TabItem>) {
  const { title, isDropTarget, layout, key, repeatSourceKey } = model.useState();
  const parentLayout = model.getParentLayout();
  const { currentTabSlug, isDropTarget: isParentDropTarget } = parentLayout.useState();
  const titleInterpolated = interpolateSectionTitle(model, title);

  const { isSelected, onSelect, isSelectable } = useElementSelection(key);
  const { isSelected: isSourceSelected } = useElementSelection(repeatSourceKey);
  const dashboardState = useDashboardState(model);
  const isEditing = isFullDashboardEditing(dashboardState);
  const mySlug = model.getSlug();
  const urlKey = parentLayout.getUrlKey();
  const isActive = mySlug === currentTabSlug;
  const myIndex = parentLayout.getTabsIncludingRepeats().findIndex((tab) => tab === model);
  const location = useLocation();
  const href = textUtil.sanitize(locationUtil.getUrlForPartial(location, { [urlKey]: mySlug }));
  const styles = useStyles2(getStyles);
  const pointerDistance = usePointerDistance();
  const [isConditionallyHidden] = useIsConditionallyHidden(model.state.conditionalRendering);
  const isClone = isRepeatCloneOrChildOf(model);
  const soloPanelContext = useSoloPanelContext();

  const isDraggable = !isClone && canArrangeLayout(dashboardState);
  const { Draggable } = useDragAndDrop(isDraggable);
  const showLayoutIndicator = isEditing && isActive;
  const layoutMode = mapIdToGridLayoutType(layout.descriptor.id);

  const tabSuffix = useMemo(() => {
    if (!showLayoutIndicator && !isConditionallyHidden) {
      return undefined;
    }

    return function TabSuffix({ className }: { className?: string }) {
      return (
        <span className={cx(className, styles.tabSuffix)}>
          {showLayoutIndicator && layoutMode && <LayoutModeIndicator layoutType={layoutMode} />}
          {isConditionallyHidden && <IsHiddenSuffix />}
        </span>
      );
    };
  }, [showLayoutIndicator, isConditionallyHidden, layoutMode, styles.tabSuffix]);

  if (isConditionallyHidden && !isEditing && !isActive) {
    return null;
  }

  if (soloPanelContext) {
    return <layout.Component model={layout} />;
  }

  let titleCollisionProps = {};

  if (!model.hasUniqueTitle()) {
    titleCollisionProps = {
      icon: 'exclamation-triangle',
      tooltip: t('dashboard.tabs-layout.tab-warning.title-not-unique', 'This title is not unique'),
    };
  }

  return (
    <Draggable key={key!} draggableId={key!} index={myIndex} isDragDisabled={!isDraggable}>
      {(dragProvided, dragSnapshot) => (
        <SectionEditActionsWrapper kind="tab" item={model} disabled={dragSnapshot.isDragging}>
          <div
            ref={(ref) => {
              dragProvided.innerRef(ref);
              model.containerRef.current = ref;
            }}
            className={cx(dragSnapshot.isDragging && styles.dragging)}
            {...dragProvided.draggableProps}
            {...dragProvided.dragHandleProps}
            style={getDraggableStyle(dragProvided.draggableProps.style, dragSnapshot)}
          >
            <Tab
              truncate
              className={cx(
                isConditionallyHidden && styles.hidden,
                // !isParentDropTarget prevents highlighting tabs during drag (we use a placeholder instead)
                isSelectable &&
                  !isSelected &&
                  !isSourceSelected &&
                  !isParentDropTarget &&
                  'dashboard-selectable-element',
                (isSelected || isSourceSelected) && !isParentDropTarget && 'dashboard-selected-element',
                (isSelected || isSourceSelected) && styles.selectedTab,
                isDropTarget && 'dashboard-drop-target'
              )}
              active={isActive}
              title={titleInterpolated}
              suffix={tabSuffix}
              href={href}
              aria-selected={isActive}
              onChangeTab={(evt) => {
                evt.preventDefault();

                const dashboard = getDashboardSceneFor(model);
                dashboard.rememberScrollPos();

                // When switching tabs, React unmounts old content and mounts new content.
                // This causes the browser to adjust scroll position if we're at the bottom of the page.
                // We use MutationObserver to detect when React has committed the DOM changes,
                // then restore scroll after the browser has completed its layout adjustments.
                const observer = new MutationObserver(() => {
                  observer.disconnect();
                  requestAnimationFrame(() => {
                    dashboard.restoreScrollPos();
                  });
                });
                observer.observe(document.body, { childList: true, subtree: true });

                // An embedded dashboard isn't synced with the page URL, which belongs to the page around
                // it: switch the tab here instead.
                if (dashboard.state.meta.isEmbedded) {
                  parentLayout.switchToTab(model);
                  return;
                }
                locationService.partial({ [urlKey]: mySlug });
              }}
              onPointerDown={(evt) => {
                evt.stopPropagation();
                pointerDistance.set(evt);
              }}
              onPointerUp={(evt) => {
                evt.stopPropagation();

                if (!isSelectable || pointerDistance.check(evt)) {
                  return;
                }

                onSelect?.(evt);
              }}
              label={titleInterpolated}
              data-tab-activation-key={key}
              data-dashboard-element-key={key}
              data-dashboard-element-type="tab"
              {...titleCollisionProps}
            />
          </div>
        </SectionEditActionsWrapper>
      )}
    </Draggable>
  );
}

function IsHiddenSuffix() {
  return (
    <Tooltip content={t('dashboard.conditional-rendering.overlay.tooltip', 'Element is hidden by show/hide rules.')}>
      <Icon name="eye-slash" />
    </Tooltip>
  );
}

interface TabItemLayoutRendererProps {
  tab: TabItem;
  isEditing?: boolean;
}

export function TabItemLayoutRenderer({ tab, isEditing }: TabItemLayoutRendererProps) {
  // Keep the tab active across tab-bar remounts (e.g. when DragDropContext loads on entering edit mode);
  // otherwise deactivation clears all state listeners while this sibling stays mounted.
  const { layout, key, conditionalRendering, $variables, $data } = useSceneObjectState(tab, {
    shouldActivateOrKeepAlive: true,
  });
  const styles = useStyles2(getStyles);
  const [_, conditionalRenderingClass, conditionalRenderingOverlay] = useIsConditionallyHidden(conditionalRendering);

  return (
    <TabContent
      className={cx(styles.tabContentContainer, isEditing && conditionalRenderingClass)}
      {...{ [DASHBOARD_DROP_TARGET_KEY_ATTR]: key }}
    >
      <SectionControlsRow variableSet={$variables} data={$data}>
        <DashboardControlsExtensionPoint section={tab} />
      </SectionControlsRow>
      <layout.Component model={layout} />
      {isEditing && conditionalRenderingOverlay}
    </TabContent>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  tabSuffix: css({
    display: 'inline-flex',
    alignItems: 'center',
    gap: theme.spacing(1),

    '&& svg': {
      margin: 0,
    },
  }),
  selectedTab: css({
    '&.dashboard-selected-element': {
      outlineOffset: '-2px',
    },
  }),
  dragging: css({
    cursor: 'move',
  }),
  hidden: css({
    opacity: 0.4,

    '&:hover': css({
      opacity: 1,
    }),
  }),
  tabContentContainer: css({
    backgroundColor: 'transparent',
    position: 'relative',
    display: 'flex',
    flexDirection: 'column',
    flex: 1,
    // Without this min height, the custom grid (SceneGridLayout) wont render
    // Should be bigger than paddingTop value
    // consist of paddingTop + 0.125 = 9px
    minHeight: theme.spacing(1 + 0.125),
    paddingTop: theme.spacing(1),

    // Show grid controls when hovering over the tab content
    '&:hover .dashboard-canvas-controls': {
      opacity: 1,
    },
    // But hide controls inside nested rows (they'll show when that row is hovered)
    '&:hover .dashboard-row-wrapper .dashboard-canvas-controls': {
      opacity: 0,
    },
    // Re-enable for the specific nested row being hovered
    '&:hover .dashboard-row-wrapper:hover .dashboard-canvas-controls': {
      opacity: 1,
    },
  }),
});

/**
 * Disabling animation as per docs in https://github.com/hello-pangea/dnd/blob/main/docs/guides/drop-animation.md?#skipping-the-drop-animation
 *
 * > If you do have use case where it makes sense to remove the drop animation you will need to add a transition-duration
 * > property of **almost** 0s. This will skip the drop animation. Do not make the transition-duration actually 0s.
 * > It should be set at a near 0s value such as 0.001s. The reason for this is that if you set transition-duration to 0s
 * > then a onTransitionEnd event will not fire - and we use that to know when the drop animation is finished.
 *
 * We want to disable the drop to cover the case:
 * - A tab is dragged to a different tab manager
 * - DashboardLaoytOrchestrator takes care of handling the drag
 * - hello-pangea/dnd takes core only of dragging within the same tab manager, but doesn't know the tab was dropped
 *   into a different manager and creates a "snap back" animation of the tab going back to its original position
 */
function getDraggableStyle(style: React.CSSProperties | undefined, snapshot: DraggableStateSnapshot) {
  if (!style || !snapshot.isDropAnimating || !snapshot.dropAnimation) {
    return style;
  }

  return {
    ...style,
    transitionDuration: '0.01s',
  };
}
