import { css } from '@emotion/css';

import { type GrafanaTheme2, locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { Tooltip, useStyles2 } from '@grafana/ui';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { contextSrv } from 'app/core/services/context_srv';
import { getPreviewAssetsFolder } from 'app/core/utils/previewAssets';
import { useSelector } from 'app/types/store';

import { useFeatureControlContext } from '../FeatureControl/FeatureControlProvider';
import { ProfileButton } from '../TopBar/ProfileButton';

import { MegaMenuFooterRow } from './MegaMenuFooterRow';
import { MegaMenuLearnMenu } from './MegaMenuLearnMenu';

export function MegaMenuUtilityFooter() {
  const styles = useStyles2(getStyles);
  const { chrome } = useGrafana();
  const adminNode = useSelector((state) => state.navIndex['cfg']);
  const profileNode = useSelector((state) => state.navIndex['profile']);
  const { isAccessible, isOpen, setIsOpen, overrides } = useFeatureControlContext();
  const featureControlActive = overrides.length > 0 || Boolean(getPreviewAssetsFolder());
  const featureControlLabel = isOpen
    ? t('feature-control.button.close-tooltip', 'Close feature control')
    : t('feature-control.button.open-tooltip', 'Open feature control');

  return (
    <div className={styles.container}>
      {/* Feature control, when it shows, is an icon at the end of the Admin row */}
      <div className={styles.iconRow}>
        {adminNode && (
          <div className={styles.rowMain}>
            <MegaMenuFooterRow
              icon="cog"
              label={t('navigation.megamenu.admin', 'Admin')}
              onClick={() => locationService.push(locationUtil.stripBaseFromUrl(adminNode.url ?? '/admin'))}
            />
          </div>
        )}
        {isAccessible && (
          <Tooltip content={featureControlLabel}>
            <MegaMenuFooterRow
              iconOnly
              icon={featureControlActive ? 'flask-bubbling' : 'flask'}
              label={t('feature-control.button.aria-label', 'Feature control')}
              highlighted={featureControlActive}
              aria-expanded={isOpen}
              onClick={() => setIsOpen(!isOpen)}
            />
          </Tooltip>
        )}
      </div>
      <MegaMenuLearnMenu />
      {contextSrv.isSignedIn && profileNode && (
        <ProfileButton
          profileNode={profileNode}
          onToggleKioskMode={chrome.onToggleKioskMode}
          placement="right-end"
          rowLabel={t('navigation.megamenu.profile', 'Profile')}
        />
      )}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  container: css({
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(0.25),
    // Lines the icons and labels up with the navigation rows, inside the footer's own horizontal padding
    margin: theme.spacing(0, -1.5),
    width: `calc(100% + ${theme.spacing(3)})`,
  }),
  iconRow: css({
    alignItems: 'center',
    display: 'flex',
    gap: theme.spacing(0.5),
    // Keeps the icon clear of the footer's edge, which the container's negative margin pulls it towards
    paddingRight: theme.spacing(1.5),
  }),
  rowMain: css({
    flex: 1,
    minWidth: 0,
  }),
});
