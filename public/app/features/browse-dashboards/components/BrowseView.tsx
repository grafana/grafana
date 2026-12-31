import { css } from '@emotion/css';
import { skipToken } from '@reduxjs/toolkit/query';
import { useCallback, useMemo } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { config } from '@grafana/runtime';
import { CallToActionCard, EmptyState, LinkButton, TextLink, useStyles2 } from '@grafana/ui';
import { useGetFrontendSettingsQuery } from 'app/api/clients/provisioning/v0alpha1';
import { useIsMobileEditDeprecated } from 'app/features/dashboard-scene/utils/mobileEditDeprecation';
import { FolderReadmePanel } from 'app/features/provisioning/components/Folders/FolderReadmePanel';
import { useIsProvisionedInstance } from 'app/features/provisioning/hooks/useIsProvisionedInstance';
import { type ManagedResourceItem } from 'app/features/provisioning/utils/managedResource';
import { useSearchStateManager } from 'app/features/search/state/SearchStateManager';
import { type DashboardViewItem } from 'app/features/search/types';
import { type FolderDTO } from 'app/types/folders';
import { useDispatch, useSelector } from 'app/types/store';

import { PAGE_SIZE } from '../api/constants';
import { useIsFolderTerminating } from '../hooks/useIsFolderTerminating';
import { canSelectItems } from '../permissions';
import { fetchNextChildrenPage } from '../state/actions';
import {
  rootItemsSelector,
  useBrowseLoadingStatus,
  useCheckboxSelectionState,
  useChildrenByParentUIDState,
  useFlatTreeState,
  useLoadNextChildrenPage,
} from '../state/hooks';
import { setAllSelection, setFolderOpenState, setItemSelectionState } from '../state/slice';
import {
  type BrowseDashboardsPermissions,
  type BrowseDashboardsState,
  type DashboardTreeSelection,
  SelectionState,
} from '../types';

import { DashboardsTree } from './DashboardsTree';

interface BrowseViewProps {
  height: number;
  width: number;
  folderUID: string | undefined;
  /** The folder in view, if any; it is the parent of the top-level rows. */
  folder?: ManagedResourceItem & Pick<FolderDTO, 'deletionTimestamp'>;
  permissions: BrowseDashboardsPermissions;
  isReadOnlyRepo?: boolean;
  isProvisionedFolder?: boolean;
}

export function BrowseView({
  folderUID,
  folder,
  width,
  height,
  permissions,
  isReadOnlyRepo,
  isProvisionedFolder,
}: BrowseViewProps) {
  const status = useBrowseLoadingStatus(folderUID);
  const dispatch = useDispatch();
  const flatTree = useFlatTreeState(folderUID, folder);
  const selectedItems = useCheckboxSelectionState();
  const childrenByParentUID = useChildrenByParentUIDState();
  const canSelect = canSelectItems(permissions);
  const provisioningEnabled = config.provisioningEnabled;
  const isMobileEditDeprecated = useIsMobileEditDeprecated();
  const isTerminating = useIsFolderTerminating(folder);
  const { data: settingsData } = useGetFrontendSettingsQuery(!provisioningEnabled ? skipToken : undefined);
  const isProvisionedInstance = useIsProvisionedInstance({ settings: settingsData });
  const rootItems = useSelector(rootItemsSelector);

  const [, stateManager] = useSearchStateManager();

  const excludeFolderUIDs = useMemo(() => {
    if (isProvisionedInstance || !provisioningEnabled) {
      return [];
    }
    // A lone repo folder with no local folders stays selectable
    if (rootItems?.items.length === 1 && settingsData?.items.length === 1) {
      return [];
    }
    // Repo root folders are not actionable from the browse page
    return settingsData?.items.map((repo) => repo.name) ?? [];
  }, [isProvisionedInstance, settingsData, provisioningEnabled, rootItems]);

  const handleFolderClick = useCallback(
    (clickedFolderUID: string, isOpen: boolean) => {
      dispatch(setFolderOpenState({ folderUID: clickedFolderUID, isOpen }));

      if (isOpen) {
        dispatch(fetchNextChildrenPage({ parentUID: clickedFolderUID, pageSize: PAGE_SIZE }));
      }
    },
    [dispatch]
  );

  const handleItemSelectionChange = useCallback(
    (item: DashboardViewItem, isSelected: boolean) => {
      dispatch(setItemSelectionState({ item, isSelected }));
    },
    [dispatch]
  );

  const handleTagClick = useCallback(
    (tag: string) => {
      stateManager.onAddTag(tag);
    },
    [stateManager]
  );

  const isSelected = useCallback(
    (item: DashboardViewItem | '$all'): SelectionState => {
      if (item === '$all') {
        // We keep the boolean $all state up to date in redux, so we can short-circut
        // the logic if we know this has been selected
        if (selectedItems.$all) {
          return SelectionState.Selected;
        }

        // Otherwise, if we have any selected items, then it should be in 'mixed' state
        for (const selection of Object.values(selectedItems)) {
          if (typeof selection === 'boolean') {
            continue;
          }

          for (const uid in selection) {
            const isSelected = selection[uid];
            if (isSelected) {
              return SelectionState.Mixed;
            }
          }
        }

        // Otherwise otherwise, nothing is selected and header should be unselected
        return SelectionState.Unselected;
      }

      const isSelected = selectedItems[item.kind][item.uid];
      if (isSelected) {
        return SelectionState.Selected;
      }

      // Because if _all_ children, then the parent is selected (and bailed in the previous check),
      // this .some check will only return true if the children are partially selected
      const isMixed = hasSelectedDescendants(item, childrenByParentUID, selectedItems);
      if (isMixed) {
        return SelectionState.Mixed;
      }

      return SelectionState.Unselected;
    },
    [selectedItems, childrenByParentUID]
  );

  const showReadme = isProvisionedFolder && folderUID;
  const styles = useStyles2(getStyles);

  const flatTreeWithReadme = useMemo(() => {
    if (!showReadme || flatTree.length === 0) {
      return flatTree;
    }

    return [
      ...flatTree,
      {
        item: { kind: 'ui' as const, uiKind: 'readme' as const, uid: `folder-readme-${folderUID}` },
        level: 0,
        isOpen: false,
      },
    ];
  }, [flatTree, showReadme, folderUID]);

  const isItemLoaded = useCallback(
    (itemIndex: number) => {
      const treeItem = flatTreeWithReadme[itemIndex];
      if (!treeItem) {
        return false;
      }
      const item = treeItem.item;
      return !(item.kind === 'ui' && item.uiKind === 'pagination-placeholder');
    },
    [flatTreeWithReadme]
  );

  const handleLoadMore = useLoadNextChildrenPage();

  if (status === 'fulfilled' && flatTree.length === 0) {
    return (
      <div className={styles.emptyState} style={{ width }}>
        {canSelect ? (
          <EmptyState
            variant="call-to-action"
            button={
              isMobileEditDeprecated || isTerminating ? undefined : (
                <LinkButton
                  href={folderUID ? `dashboard/new?folderUid=${folderUID}` : 'dashboard/new'}
                  icon="plus"
                  size="lg"
                  disabled={isReadOnlyRepo}
                >
                  <Trans i18nKey="browse-dashboards.empty-state.button-title">Create dashboard</Trans>
                </LinkButton>
              )
            }
            message={
              folderUID
                ? t('browse-dashboards.empty-state.title-folder', "This folder doesn't have any dashboards yet")
                : t('browse-dashboards.empty-state.title', "You haven't created any dashboards yet")
            }
          >
            {folderUID && !isReadOnlyRepo && (
              <Trans i18nKey="browse-dashboards.empty-state.pro-tip">
                Add/move dashboards to your folder at{' '}
                <TextLink external={false} href="/dashboards">
                  Browse dashboards
                </TextLink>
              </Trans>
            )}
          </EmptyState>
        ) : (
          <CallToActionCard
            callToActionElement={
              <span>
                <Trans i18nKey="browse-dashboards.browse-view.this-folder-is-empty">This folder is empty</Trans>
              </span>
            }
          />
        )}
        {showReadme && <FolderReadmePanel folderUID={folderUID} />}
      </div>
    );
  }

  return (
    <DashboardsTree
      permissions={permissions}
      items={flatTreeWithReadme}
      folderUID={folderUID}
      width={width}
      height={height}
      isSelected={isSelected}
      onFolderClick={handleFolderClick}
      onAllSelectionChange={(newState) =>
        dispatch(setAllSelection({ isSelected: newState, folderUID, excludeFolderUIDs }))
      }
      onItemSelectionChange={handleItemSelectionChange}
      isItemLoaded={isItemLoaded}
      requestLoadMore={handleLoadMore}
      onTagClick={handleTagClick}
    />
  );
}

function hasSelectedDescendants(
  item: DashboardViewItem,
  childrenByParentUID: BrowseDashboardsState['childrenByParentUID'],
  selectedItems: DashboardTreeSelection
): boolean {
  // Only folders have children
  if (item.kind !== 'folder') {
    return false;
  }

  const collection = childrenByParentUID[item.uid];
  if (!collection) {
    return false;
  }

  return collection.items.some((v) => {
    const thisIsSelected = selectedItems[v.kind][v.uid];
    if (thisIsSelected) {
      return thisIsSelected;
    }

    return hasSelectedDescendants(v, childrenByParentUID, selectedItems);
  });
}

const getStyles = (theme: GrafanaTheme2) => ({
  emptyState: css({
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(2),
  }),
});
