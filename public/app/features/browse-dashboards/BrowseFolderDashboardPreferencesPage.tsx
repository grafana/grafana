import { useState } from 'react';
import { Navigate, useParams } from 'react-router-dom-v5-compat';

import { locationUtil } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { isFetchError } from '@grafana/runtime';
import { useFlagGrafanaDashboardPreferences } from '@grafana/runtime/internal';
import { Alert } from '@grafana/ui';
import {
  type DashboardPreferencesMergedSource,
  useGetDashboardPreferencesQuery,
  useGetMergedDashboardPreferencesQuery,
} from 'app/api/clients/dashboard/v2beta1';
import { useGetCombinedFolderQuery } from 'app/api/clients/folder/v1beta1/hooks';
import { Page } from 'app/core/components/Page/Page';
import { contextSrv } from 'app/core/services/context_srv';
import { DashboardPreferencesForm } from 'app/features/dashboard-preferences/DashboardPreferencesForm';
import { folderTierName, toInherited } from 'app/features/dashboard-preferences/model';
import { canHaveDashboardPreferences } from 'app/features/folders/state/navModel';
import { type FolderDTO } from 'app/types/folders';

import { FolderDetailsActions } from './components/FolderDetailsActions/FolderDetailsActions';
import { FolderPageTitle } from './components/FolderPageTitle';
import { useNavModel } from './hooks/useNavModel';

// The parents subresource stops at a parent the caller can't read and gives it an empty title.
const isReadable = (parent: { title: string }) => parent.title !== '';

const parentFolderLabel = () => t('browse-dashboards.folder-dashboard-preferences.parent-folder', 'a parent folder');

/** The nearest parent's uid, or 'general' at the top level; undefined when that parent can't be read. */
export function inheritanceFolder(folder: FolderDTO): string | undefined {
  const parent = folder.parents?.at(-1);
  if (!parent) {
    return 'general';
  }
  return isReadable(parent) ? parent.uid : undefined;
}

export function folderInheritedLabel(
  folder: FolderDTO,
  orgName: string
): (source: DashboardPreferencesMergedSource) => string {
  return (source) => {
    if (source.tier === 'org') {
      return orgName;
    }
    // The API leaves out the name of a parent folder the caller can't read.
    const parent = folder.parents?.find((candidate) => folderTierName(candidate.uid) === source.name);
    return parent && isReadable(parent) ? parent.title : parentFolderLabel();
  };
}

/** Where the page sends a folder that can't have dashboard preferences: its Dashboards tab. */
export function folderRedirect(folder: FolderDTO): string {
  // The root folder has no url. A folder url includes appSubUrl, which the router adds again.
  return folder.url ? locationUtil.stripBaseFromUrl(folder.url) : '/dashboards';
}

export function folderChain(folder: FolderDTO, orgName: string): string[] {
  const parents = folder.parents ?? [];
  // Nothing above an unreadable parent is known, so it and everything above it become one entry.
  let firstShown = 0;
  parents.forEach((parent, index) => {
    if (!isReadable(parent)) {
      firstShown = index + 1;
    }
  });
  return [
    t('dashboard-preferences.row.default', 'Grafana default'),
    orgName,
    ...(firstShown > 0 ? ['…'] : []),
    ...parents.slice(firstShown).map((parent) => parent.title),
    folder.title,
  ];
}

function BrowseFolderDashboardPreferencesPage() {
  const { uid: folderUID = '' } = useParams();
  const enabled = useFlagGrafanaDashboardPreferences();
  const { data: folderDTO, isLoading: isFolderLoading } = useGetCombinedFolderQuery(folderUID);
  const navModel = useNavModel(folderDTO, 'dashboard-preferences');
  // The combined folder query keeps returning the previous folder while the next one loads.
  const folder = folderDTO?.uid === folderUID ? folderDTO : undefined;
  const tierName = folderTierName(folderUID);

  // Wait for the folder, so one that can't have preferences is redirected without reading them.
  const skip = !enabled || !folder || !canHaveDashboardPreferences(folder);
  const storedQuery = useGetDashboardPreferencesQuery({ name: tierName }, { skip });
  const parentUID = folder && inheritanceFolder(folder);
  // merged refuses a folder the caller can't read, so for an unreadable parent read it for this folder instead.
  const mergedFolder = folder && (parentUID ?? folder.uid);
  const mergedQuery = useGetMergedDashboardPreferencesQuery({ folder: mergedFolder, includeUser: false }, { skip });
  // Remounting the form replaces its edits with the stored tier, which only a conflict calls for.
  const [formKey, setFormKey] = useState(0);
  const [savedFolderUID, setSavedFolderUID] = useState<string>();

  if (folder && (!enabled || !canHaveDashboardPreferences(folder))) {
    return <Navigate replace to={folderRedirect(folder)} />;
  }

  // currentData, not data: on another folder, data still holds the previous folder's tier.
  const stored = storedQuery.currentData;
  const merged = mergedQuery.currentData;
  // The folder tier doesn't exist until someone first saves it.
  const notFound = isFetchError(storedQuery.error) && storedQuery.error.status === 404;
  // A refetch keeps the last error until it settles, so only the first load blanks the page. After a save, the
  // form shows what was saved, and a refetch that fails doesn't replace it.
  const storedLoading = !stored && !storedQuery.error;
  const mergedLoading = Boolean(mergedFolder) && !merged && !mergedQuery.error;
  const mergedFailed = Boolean(mergedQuery.error) && !merged;
  const inheritedUnknown = mergedFailed ? 'all' : parentUID ? undefined : 'set-fields';
  const loading = folder ? storedLoading || mergedLoading : isFolderLoading || Boolean(folderDTO);
  const failed = Boolean(storedQuery.error) && !notFound && !stored && savedFolderUID !== folderUID;

  const orgName = contextSrv.user.orgName;

  const onConflict = async () => {
    // A conflict means someone else changed the tier, so what it inherits may have changed too.
    const [result] = await Promise.all([storedQuery.refetch(), mergedQuery.refetch()]);
    // A failed refetch keeps the last tier, so remounting would drop the edits for the same stale tier.
    if (!result.error || (isFetchError(result.error) && result.error.status === 404)) {
      setFormKey((key) => key + 1);
    }
  };

  return (
    <Page
      navId="dashboards/browse"
      pageNav={navModel}
      renderTitle={(title) => <FolderPageTitle title={title} folder={folderDTO} />}
      actions={folderDTO && <FolderDetailsActions folderDTO={folderDTO} />}
    >
      <Page.Contents isLoading={loading}>
        {!folderDTO && (
          <Alert title={t('browse-dashboards.folder-dashboard-preferences.folder-not-found', 'Folder not found')} />
        )}
        {folder && failed && (
          <Alert
            severity="error"
            title={t(
              'browse-dashboards.folder-dashboard-preferences.load-error',
              'Failed to load dashboard preferences'
            )}
          />
        )}
        {folder && !loading && !failed && mergedFailed && (
          <Alert
            severity="warning"
            title={t(
              'browse-dashboards.folder-dashboard-preferences.inherited-load-error',
              "Couldn't load inherited values"
            )}
          />
        )}
        {folder && !loading && !failed && (
          <DashboardPreferencesForm
            key={`${folder.uid}-${formKey}`}
            tierName={tierName}
            tierLabel={folder.title}
            title={t(
              'browse-dashboards.folder-dashboard-preferences.title',
              'Dashboard preferences for {{folderTitle}}',
              { folderTitle: folder.title }
            )}
            intro={
              <Trans i18nKey="browse-dashboards.folder-dashboard-preferences.intro">
                New dashboards in this folder and its subfolders start with these values. People can still change them
                for the dashboards they create. Existing dashboards don&apos;t change.
              </Trans>
            }
            chain={folderChain(folder, orgName)}
            inherited={toInherited(merged)}
            inheritedLabel={folderInheritedLabel(folder, orgName)}
            inheritedUnknown={inheritedUnknown}
            stored={notFound ? undefined : stored}
            readOnly={!folder.canAdmin}
            onSaved={() => setSavedFolderUID(folderUID)}
            onConflict={onConflict}
          />
        )}
      </Page.Contents>
    </Page>
  );
}

export default BrowseFolderDashboardPreferencesPage;
