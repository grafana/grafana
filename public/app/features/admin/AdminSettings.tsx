import { useAsync } from 'react-use';

import { Trans, t } from '@grafana/i18n';
import { getBackendSrv } from '@grafana/runtime';
import { Alert } from '@grafana/ui';
import { Page } from 'app/core/components/Page/Page';
import { useSelector } from 'app/types/store';

import { AdminSettingsTable } from './AdminSettingsTable';

export type Settings = { [key: string]: { [key: string]: string } };

function AdminSettings() {
  const { loading, value: settings } = useAsync(() => getBackendSrv().get<Settings>('/api/admin/settings'), []);
  // The menu lists this page only to people who can read every setting. Someone who can read some of
  // them (an Admin on Grafana Cloud) still sees those here, so title the page without its menu entry.
  const hasNavEntry = useSelector((state) => Boolean(state.navIndex['server-settings']));
  const nav = hasNavEntry
    ? { navId: 'server-settings' }
    : { navId: 'cfg', pageNav: { text: t('admin.settings.title', 'Settings') } };

  return (
    <Page {...nav}>
      <Page.Contents>
        <Alert severity="info" title="">
          <Trans i18nKey="admin.settings.info-description">
            These system settings are defined in grafana.ini or custom.ini (or overridden in ENV variables). To change
            these you currently need to restart Grafana.
          </Trans>
        </Alert>

        {loading && <AdminSettingsTable.Skeleton />}

        {settings && <AdminSettingsTable settings={settings} />}
      </Page.Contents>
    </Page>
  );
}

export default AdminSettings;
