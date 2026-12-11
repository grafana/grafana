import { css } from '@emotion/css';
import { useEffect, useRef } from 'react';
import { useLocation } from 'react-router-dom-v5-compat';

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
  const { pathname, search } = useLocation();
  const lastLocation = useRef(pathname + search);
  useEffect(() => {
    // Admin, Learn and Profile all navigate, so a change of location closes an undocked menu
    if (lastLocation.current !== pathname + search) {
      lastLocation.current = pathname + search;
      onNavigate?.();
    }
  }, [pathname, search, onNavigate]);
  const userName = contextSrv.user.name || contextSrv.user.login;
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
    <div className={styles.container}>
      {adminNode && (
        <MegaMenuFooterLink
          icon="cog"
          label={t('navigation.megamenu.admin', 'Admin')}
          href={locationUtil.assureBaseUrl(adminNode.url ?? '/admin')}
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
            label={userName}
            aria-label={t('navigation.profile.tooltip', 'Profile: {{name}}', { name: userName })}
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
