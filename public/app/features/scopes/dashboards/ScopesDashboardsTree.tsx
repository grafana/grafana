import { css } from '@emotion/css';

import { type GrafanaTheme2, urlUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { useFlagGrafanaVisualDesignRefresh } from '@grafana/runtime/internal';
import { Icon, IconButton, Spinner, useStyles2 } from '@grafana/ui';
import { useQueryParams } from 'app/core/hooks/useQueryParams';

import { useScopesServices } from '../ScopesContextProvider';
import { useScopeActions } from '../selector/useScopeActions';

import { ScopesNavigationTreeLink } from './ScopesNavigationTreeLink';
import { type OnFolderUpdate, type SuggestedNavigationsFolder, type SuggestedNavigationsFoldersMap } from './types';

export interface ScopesDashboardsTreeProps {
  subScope?: string;
  folders: SuggestedNavigationsFoldersMap;
  folderPath: string[];
  subScopePath?: string[];
  onFolderUpdate: OnFolderUpdate;
  /** Called after a navigation link is clicked, e.g. so an overlay nav menu can close itself. */
  onNavigate?: () => void;
  /** Whether this tree is rendered inside the mega menu section rather than the legacy standalone
   * docked drawer. Threaded through to the leaf components, which gate their color styles on it. */
  megaMenuStyle?: boolean;
}

export function ScopesDashboardsTree({
  subScopePath,
  subScope,
  folders,
  folderPath,
  onFolderUpdate,
  onNavigate,
  megaMenuStyle,
}: ScopesDashboardsTreeProps) {
  const [queryParams] = useQueryParams();
  const styles = useStyles2(getStyles);

  const folderId = folderPath[folderPath.length - 1];
  const folder = folders[folderId];

  // Separate regular items from subScope items
  const regularFolders: Array<[string, (typeof folder.folders)[string]]> = [];
  const subScopeFolders: Array<[string, (typeof folder.folders)[string]]> = [];

  Object.entries(folder.folders).forEach(([subFolderId, subFolder]) => {
    if (subFolder.subScopeName) {
      subScopeFolders.push([subFolderId, subFolder]);
    } else {
      regularFolders.push([subFolderId, subFolder]);
    }
  });

  const regularNavigations = Object.values(folder.suggestedNavigations);

  const hasRegularContent = regularFolders.length > 0 || regularNavigations.length > 0;
  const hasSubScopeContent = subScopeFolders.length > 0;

  return (
    <div role="tree">
      {/* Regular folders and navigations */}
      {regularFolders.map(([subFolderId, subFolder]) => (
        <ScopesDashboardsTreeFolderItem
          key={subFolderId}
          // Inherit parent subScope so dashboards under group folders still write nav_scope_path.
          subScope={subScope}
          subScopePath={subScopePath}
          folder={subFolder}
          folders={folder.folders}
          folderPath={[...folderPath, subFolderId]}
          onFolderUpdate={onFolderUpdate}
          onNavigate={onNavigate}
          megaMenuStyle={megaMenuStyle}
        />
      ))}
      {regularNavigations.map((navigation) => (
        <ScopesNavigationTreeLink
          subScope={subScope}
          subScopePath={subScopePath}
          key={navigation.id + navigation.title}
          to={urlUtil.renderUrl(navigation.url, queryParams)}
          title={navigation.title}
          id={navigation.id}
          onNavigate={onNavigate}
          megaMenuStyle={megaMenuStyle}
        />
      ))}

      {/* Separator between regular and subScope sections */}
      {hasRegularContent && hasSubScopeContent && <hr className={styles.separator} />}

      {/* SubScope folders */}
      {subScopeFolders.map(([subFolderId, subFolder]) => (
        <ScopesDashboardsTreeFolderItem
          key={subFolderId}
          subScopePath={[...(subScopePath ?? []), subFolder.subScopeName ?? '']}
          folder={subFolder}
          folders={folder.folders}
          folderPath={[...folderPath, subFolderId]}
          onFolderUpdate={onFolderUpdate}
          onNavigate={onNavigate}
          megaMenuStyle={megaMenuStyle}
        />
      ))}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  separator: css({
    border: 'none',
    borderTop: `1px solid ${theme.colors.border.weak}`,
    margin: theme.spacing(1, 0),
  }),
});

export interface ScopesDashboardsTreeFolderItemProps {
  folder: SuggestedNavigationsFolder;
  folderPath: string[];
  folders: SuggestedNavigationsFoldersMap;
  onFolderUpdate: OnFolderUpdate;
  /** Inherited from a parent ChildScope folder; used by group folders that have no subScopeName of their own. */
  subScope?: string;
  subScopePath?: string[];
  /** Called after a navigation link is clicked, e.g. so an overlay nav menu can close itself. */
  onNavigate?: () => void;
  /** Whether this item is rendered inside the mega menu section rather than the legacy standalone
   * docked drawer. Gates the color styles that match the regular mega-menu nav items, so the old
   * drawer (which renders this same component) keeps its original, unstyled look. */
  megaMenuStyle?: boolean;
}

export function ScopesDashboardsTreeFolderItem({
  subScope,
  subScopePath,
  folder,
  folderPath,
  folders,
  onFolderUpdate,
  onNavigate,
  megaMenuStyle,
}: ScopesDashboardsTreeFolderItemProps) {
  const visualRefreshEnabled = useFlagGrafanaVisualDesignRefresh();
  const styles = useStyles2(getScopesDashboardsTreeFolderItemStyles, megaMenuStyle, visualRefreshEnabled);

  const { isScopesServiceAvailable, changeScopes } = useScopeActions();
  const scopesDashboardsService = useScopesServices()?.scopesDashboardsService ?? undefined;
  return (
    <div className={styles.container} role="treeitem" aria-selected={folder.expanded}>
      <div className={styles.row}>
        <button
          className={styles.expand}
          data-testid={`scopes-dashboards-${folder.title}-expand`}
          aria-label={
            folder.expanded ? t('scopes.dashboards.collapse', 'Collapse') : t('scopes.dashboards.expand', 'Expand')
          }
          onClick={() => {
            onFolderUpdate(folderPath, !folder.expanded);
          }}
        >
          <Icon name={!folder.expanded ? 'angle-right' : 'angle-down'} className={styles.icon} />

          <span className={styles.titleContainer}>{folder.title}</span>
          {folder.loading && <Spinner inline size="sm" className={styles.loadingIcon} />}
        </button>

        {folder.subScopeName && !folder.disableSubScopeSelection && (
          <IconButton
            className={styles.exchangeIcon}
            tooltip={t('scopes.dashboards.exchange', 'Change root scope to {{scope}}', {
              scope: folder.subScopeName || '',
            })}
            name="exchange-alt"
            onClick={async (e) => {
              e.preventDefault();
              e.stopPropagation();
              if (folder.subScopeName && isScopesServiceAvailable) {
                const activeSubScopePath = scopesDashboardsService?.state.navScopePath;
                // Check if the active scope is a child of the current folder's scope
                const activeScope = activeSubScopePath?.[activeSubScopePath.length - 1];
                const folderLocationInActivePath = activeSubScopePath?.indexOf(folder.subScopeName) ?? -1;

                await scopesDashboardsService?.setNavigationScope(
                  folderLocationInActivePath >= 0 ? folder.subScopeName : undefined,
                  undefined,
                  activeSubScopePath?.slice(folderLocationInActivePath + 1) ?? []
                );
                // Now changeScopes will skip fetchDashboards because navigationScope is set
                changeScopes(folderLocationInActivePath >= 0 && activeScope ? [activeScope] : [folder.subScopeName], {
                  redirect: false,
                });
              }
            }}
          />
        )}
      </div>

      {folder.expanded && (
        <div className={styles.children}>
          <ScopesDashboardsTree
            subScopePath={subScopePath}
            subScope={folder.subScopeName ?? subScope}
            folders={folders}
            folderPath={folderPath}
            onFolderUpdate={onFolderUpdate}
            onNavigate={onNavigate}
            megaMenuStyle={megaMenuStyle}
          />
        </div>
      )}
    </div>
  );
}

const getScopesDashboardsTreeFolderItemStyles = (
  theme: GrafanaTheme2,
  megaMenuStyle?: boolean,
  visualRefreshEnabled?: boolean
) => {
  return {
    container: css({
      display: 'flex',
      flexDirection: 'column',
      padding: theme.spacing(0.5, 0),
    }),
    row: css({
      display: 'flex',
      alignItems: 'flex-start',
      gap: theme.spacing(1),
      width: '100%',
    }),
    expand: css({
      alignItems: 'flex-start',
      background: 'none',
      border: 0,
      display: 'flex',
      gap: theme.spacing(1),
      margin: 0,
      padding: 0,
      textAlign: 'left',
      wordBreak: 'break-word',
      flex: 1,
    }),
    // Matches the regular nav items' icon tint (MegaMenuItem.tsx) so this tree's icons read as part
    // of the same nav rather than a visually distinct drawer transplant. Mega-menu-only - the legacy
    // standalone drawer (which renders this same component) keeps its original, unstyled look.
    icon: css({
      marginTop: theme.spacing(0.25),
      color: megaMenuStyle && visualRefreshEnabled ? theme.colors.accent.text : undefined,
    }),
    // Matches the regular nav items' base (non-active) text color (MegaMenuItemText.tsx). Mega-menu-only.
    titleContainer: css({
      display: 'flex',
      alignItems: 'center',
      flex: 1,
      color: megaMenuStyle ? theme.colors.text.secondary : undefined,
    }),
    exchangeIcon: css({
      opacity: 0.7,
      flexShrink: 0,
      marginTop: theme.spacing(0.25),
    }),
    loadingIcon: css({
      flexShrink: 0,
      marginLeft: theme.spacing(0.5),
      marginTop: theme.spacing(0.25),
    }),
    children: css({
      paddingLeft: theme.spacing(2),
      marginLeft: theme.spacing(1),
      borderLeft: `1px solid ${theme.colors.border.weak}`,
    }),
  };
};
