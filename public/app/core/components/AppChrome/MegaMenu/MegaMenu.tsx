import { css, cx } from '@emotion/css';
import { type DOMAttributes } from '@react-types/shared';
import { memo, forwardRef, useId } from 'react';

import { type GrafanaTheme2, type NavModelItem } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import {
  useFlagGrafanaMegaMenuPeekAndDock,
  useFlagGrafanaMegaMenuResizable,
  useFlagGrafanaScopesDashboardsMegaMenu,
  useFlagGrafanaVisualDesignRefresh,
} from '@grafana/runtime/internal';
import { ErrorBoundaryAlert, ScrollContainer, useStyles2, IconButton } from '@grafana/ui';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { ScopesDashboardsMegaMenuSection } from 'app/features/scopes/dashboards/ScopesDashboardsMegaMenuSection';

import { MegaMenuExtensionPoint } from './MegaMenuExtensionPoint';
import { DOCK_MENU_BUTTON_ID, MegaMenuHeader } from './MegaMenuHeader';
import { MegaMenuItem } from './MegaMenuItem';
import { MegaMenuResizeHandle } from './MegaMenuResizeHandle';
import { useMegaMenuSectionExtension } from './MegaMenuSectionExtensionPoint';
import { useMegaMenuNavigation } from './hooks';
import { MENU_WIDTH } from './menuWidth';
import { useMegaMenuSectionCollapsed, useMegaMenuSectionSplitter } from './useMegaMenuSectionSplitter';

export interface Props extends DOMAttributes {
  onClose: () => void;
}

export const MegaMenu = memo(
  forwardRef<HTMLDivElement, Props>(({ onClose, ...restProps }, ref) => {
    const visualRefreshEnabled = useFlagGrafanaVisualDesignRefresh();
    const scopesMegaMenuEnabled = useFlagGrafanaScopesDashboardsMegaMenu();
    const styles = useStyles2(getStyles);
    const { chrome } = useGrafana();
    const state = chrome.useState();
    const { navItems, starredItemsLoading, starredItemsError, activeItem, isPinned, onPinItem, isSaving } =
      useMegaMenuNavigation();
    const onNavigate = state.megaMenuDocked ? undefined : onClose;
    const [sectionCollapsed, setSectionCollapsed] = useMegaMenuSectionCollapsed();
    const section = useMegaMenuSectionExtension({
      onNavigate,
      collapsed: sectionCollapsed,
      onCollapsedChange: setSectionCollapsed,
    });
    const { containerProps, navProps, separatorProps, sectionProps, sectionShown } = useMegaMenuSectionSplitter(
      section !== null,
      sectionCollapsed
    );

    const peekAndDock = useFlagGrafanaMegaMenuPeekAndDock();
    const resizable = useFlagGrafanaMegaMenuResizable();
    const navId = useId();

    const handleDockedMenu = () => {
      chrome.setMegaMenuDocked(!state.megaMenuDocked);
      if (state.megaMenuDocked) {
        chrome.setMegaMenuOpen(false);
      }
    };

    const renderNavItem = (link: NavModelItem) => (
      <MegaMenuItem
        key={link.text}
        link={link}
        isPinned={isPinned}
        onClick={onNavigate}
        activeItem={activeItem}
        onPin={onPinItem}
        loadingChildren={link.id === 'starred' && starredItemsLoading}
        childrenLoadError={link.id === 'starred' && starredItemsError}
        disabled={isSaving}
      />
    );

    const navLabel = t('navigation.megamenu.list-label', 'Navigation');

    return (
      <div data-testid={selectors.components.NavMenu.Menu} ref={ref} {...restProps}>
        <MegaMenuHeader handleDockedMenu={handleDockedMenu} onClose={onClose} />
        <nav
          id={navId}
          className={cx(styles.content, state.megaMenuDocked && styles.contentDocked)}
          aria-label={navLabel}
        >
          <div {...containerProps}>
            <div {...navProps}>
              <div className={styles.scrollArea}>
                <ScrollContainer height="100%" overflowX="hidden" showScrollIndicators={!visualRefreshEnabled}>
                  <>
                    {scopesMegaMenuEnabled && (
                      <ErrorBoundaryAlert boundaryName="scopes-dashboards-mega-menu">
                        <ScopesDashboardsMegaMenuSection onNavigate={onNavigate} />
                      </ErrorBoundaryAlert>
                    )}
                    <ul className={styles.itemList} aria-label={navLabel}>
                      {navItems.map((link) => renderNavItem(link))}
                    </ul>
                    {!sectionShown && <MegaMenuExtensionPoint />}
                  </>
                </ScrollContainer>
              </div>
            </div>
            {section && (
              <>
                {sectionCollapsed ? (
                  <hr className={styles.dividerLine} />
                ) : (
                  <div {...separatorProps} className={cx(separatorProps.className, styles.sectionSeparator)} />
                )}
                <div {...sectionProps} data-testid="mega-menu-section">
                  {section}
                </div>
              </>
            )}
          </div>
          {/* Below a plugin section, as the navigation's end then sits above the section, out of sight. The divider
              marks where the section, which scrolls, ends. */}
          {sectionShown && (
            <div className={styles.menuAction}>
              <hr className={cx(styles.dividerLine, styles.menuActionDivider)} />
              <div>
                <MegaMenuExtensionPoint />
              </div>
            </div>
          )}
          {!peekAndDock && <hr className={styles.dividerLine} />}
          {!peekAndDock && (
            <div className={styles.footer}>
              <IconButton
                id={DOCK_MENU_BUTTON_ID}
                className={styles.dockMenuButton}
                tooltip={
                  state.megaMenuDocked
                    ? t('navigation.megamenu.undock', 'Undock menu')
                    : t('navigation.megamenu.dock', 'Dock menu')
                }
                name="web-section-alt"
                onClick={handleDockedMenu}
                variant="secondary"
              />
            </div>
          )}
        </nav>
        {/* After the navigation it resizes, so a screen reader reaches the navigation first. */}
        {resizable && (
          <MegaMenuResizeHandle width={state.megaMenuWidth} controls={navId} onWidthChange={chrome.setMegaMenuWidth} />
        )}
      </div>
    );
  })
);

MegaMenu.displayName = 'MegaMenu';

const getStyles = (theme: GrafanaTheme2) => {
  return {
    content: css({
      display: 'flex',
      flexDirection: 'column',
      minHeight: 0,
      flexGrow: 1,
      position: 'relative',
      paddingTop: theme.spacing(0.5),
    }),
    contentDocked: css({
      paddingTop: theme.spacing(0),
    }),
    menuAction: css({
      flexShrink: 0,
      // The divider above already leaves room, so the action's own vertical spacing, which suits the end of the
      // navigation it used to follow, would double the gap.
      '& > div > *': {
        marginTop: 0,
        marginBottom: 0,
        paddingTop: 0,
        paddingBottom: 0,
      },
      // Room below the action when it ends the menu. A footer divider below it brings its own.
      '&:last-child > div': {
        paddingBottom: theme.spacing(1),
      },
      // Hidden with its divider while the plugin renders nothing, for example for a user it has nothing to offer.
      '&:has(> div:empty)': {
        display: 'none',
        // The footer divider then follows the section directly, which already leaves room below its last row.
        '& + hr': {
          marginTop: 0,
        },
      },
    }),
    // The section above already leaves room below its last row.
    menuActionDivider: css({
      marginTop: 0,
    }),
    scrollArea: css({
      flex: 1,
      minHeight: 0,
    }),
    // The divider between the navigation and the plugin section, drawn under the resize handle's hover band. Its
    // height gives it a wider gap than the footer divider's: this one separates two sections, not a footer.
    sectionSeparator: css({
      margin: theme.spacing(0, 1),
      // A 1px line across the middle of the taller drag target.
      background: `linear-gradient(${theme.colors.border.weak}, ${theme.colors.border.weak}) center / 100% 1px no-repeat`,
    }),
    itemList: css({
      boxSizing: 'border-box',
      display: 'flex',
      flexDirection: 'column',
      listStyleType: 'none',
      padding: theme.spacing(1, 1, 2, 1),
      [theme.breakpoints.up('md')]: {
        width: MENU_WIDTH,
      },
    }),
    // Divider between the nav and the footer
    dividerLine: css({
      border: 'none',
      flexShrink: 0,
      height: 1,
      background: `linear-gradient(90deg, transparent 0%, ${theme.colors.border.weak} 20%, ${theme.colors.border.weak} 80%, transparent 100%)`,
      margin: theme.spacing(1),
    }),
    footer: css({
      alignItems: 'center',
      display: 'flex',
      flexShrink: 0,
      justifyContent: 'space-between',
      padding: theme.spacing(0.5, 2, 1.5, 2),
    }),
    dockMenuButton: css({
      display: 'none',
      marginLeft: 'auto',

      [theme.breakpoints.up('xl')]: {
        display: 'inline-flex',
      },
    }),
  };
};
