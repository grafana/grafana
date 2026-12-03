import { css } from '@emotion/css';

import { type GrafanaTheme2, locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { useStyles2 } from '@grafana/ui';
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

  return (
    <div className={styles.container}>
      {adminNode && (
        <MegaMenuFooterRow
          icon="cog"
          label={t('navigation.megamenu.admin', 'Admin')}
          onClick={() => locationService.push(locationUtil.stripBaseFromUrl(adminNode.url ?? '/admin'))}
        />
      )}
      <MegaMenuLearnMenu />
      {isAccessible && (
        <MegaMenuFooterRow
          icon={featureControlActive ? 'flask-bubbling' : 'flask'}
          label={t('navigation.megamenu.feature-control', 'Feature control')}
          highlighted={featureControlActive}
          aria-expanded={isOpen}
          onClick={() => setIsOpen(!isOpen)}
        />
      )}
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
});
