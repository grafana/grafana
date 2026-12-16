import { css } from '@emotion/css';

import { type GrafanaTheme2, locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Dropdown, Menu, MenuItem, useStyles2 } from '@grafana/ui';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { NavID } from 'app/core/navtree/constants';
import { contextSrv } from 'app/core/services/context_srv';
import { useSelector } from 'app/types/store';

import { useOrganizations } from '../OrganizationSwitcher/useOrganizations';
import { ProfileMenu } from '../TopBar/ProfileMenu';

import { MegaMenuFooterLink, MegaMenuFooterRow } from './MegaMenuFooterRow';
import { MegaMenuLearnMenu } from './MegaMenuLearnMenu';
import { enrichWithInteractionTracking } from './utils';

const ORG_LIST_STYLES = { maxHeight: '60vh', overflowY: 'auto' } as const;

interface Props {
  /** Closes the menu after navigating, when it is not docked. */
  onNavigate?: () => void;
}

export function MegaMenuUtilityFooter({ onNavigate }: Props) {
  const styles = useStyles2(getStyles);
  const { chrome } = useGrafana();
  const adminNode = useSelector((state) => state.navIndex[NavID.cfg]);
  const profileNode = useSelector((state) => state.navIndex['profile']);
  // The mega menu header's organization switcher moves into the profile menu
  const { orgs, switchOrganization } = useOrganizations();
  const hasSeveralOrgs = orgs.length > 1;
  const userName = contextSrv.user.name || contextSrv.user.login;
  const profileLabel = t('navigation.profile.aria-label', 'Profile');
  const currentOrgName = orgs.find((org) => org.orgId === contextSrv.user.orgId)?.name ?? contextSrv.user.orgName;

  const orgItems = orgs.map((org) => (
    <MenuItem
      key={org.orgId}
      label={org.name}
      description={org.role}
      active={org.orgId === contextSrv.user.orgId}
      onClick={() => switchOrganization(org)}
    />
  ));

  return (
    // Clicks in the menus bubble up through their portals, so a link or action anywhere in the footer lands here
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
    <div
      className={styles.container}
      onClick={(e) =>
        e.target instanceof Element && e.target.closest('a, [role="menuitem"]:not([aria-haspopup])') && onNavigate?.()
      }
    >
      {adminNode && (
        <MegaMenuFooterLink
          icon="cog"
          label={t('navigation.megamenu.admin', 'Admin')}
          href={locationUtil.assureBaseUrl(adminNode.url ?? '/admin')}
          onClick={enrichWithInteractionTracking(adminNode, false).onClick}
        />
      )}
      <MegaMenuLearnMenu />
      {contextSrv.isSignedIn && profileNode && (
        <ProfileMenu
          profileNode={profileNode}
          onToggleKioskMode={chrome.onToggleKioskMode}
          placement="right-end"
          detail={hasSeveralOrgs ? currentOrgName : undefined}
          menuItems={
            hasSeveralOrgs && (
              <MenuItem
                icon="building"
                label={t('navigation.profile.switch-organization', 'Switch organization')}
                childItems={orgItems}
                customSubMenuContainerStyles={ORG_LIST_STYLES}
              />
            )
          }
        >
          <MegaMenuFooterRow
            imgSrc={contextSrv.user.gravatarUrl}
            label={userName || profileLabel}
            aria-label={
              userName ? t('navigation.profile.tooltip', 'Profile: {{name}}', { name: userName }) : profileLabel
            }
          />
        </ProfileMenu>
      )}
      {contextSrv.isSignedIn && !profileNode && hasSeveralOrgs && (
        <Dropdown
          overlay={
            <Menu>
              <div style={ORG_LIST_STYLES}>{orgItems}</div>
            </Menu>
          }
          placement="right-end"
        >
          <MegaMenuFooterRow
            icon="building"
            label={t('navigation.profile.switch-organization', 'Switch organization')}
          />
        </Dropdown>
      )}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  container: css({
    display: 'flex',
    flexDirection: 'column',
    flexShrink: 0,
    gap: theme.spacing(0.25),
    // Lines the icons and labels up with the navigation rows
    padding: theme.spacing(0, 0.5, 1),
  }),
});
