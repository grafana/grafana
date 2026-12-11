import { useEffect, useState } from 'react';
import { useLocation, useParams } from 'react-router-dom-v5-compat';

import { locationUtil, urlUtil } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { isFetchError } from '@grafana/runtime';
import { Alert, Button, DeleteButton, LinkButton, Stack, Tab, TabContent, TabsBar } from '@grafana/ui';
import { CodeMirrorEditor } from '@grafana/ui/unstable';
import {
  type ResourceWrapper,
  useDeleteRepositoryFilesWithPathMutation,
  useGetRepositoryFilesWithPathQuery,
  useReplaceRepositoryFilesWithPathMutation,
} from 'app/api/clients/provisioning/v0alpha1';
import { Page } from 'app/core/components/Page/Page';
import { useQueryParams } from 'app/core/hooks/useQueryParams';
import { CORE_KINDS, findKind, useKinds } from 'app/core/kinds/coreKinds';

import { PROVISIONING_PREVIEW_URL } from '../constants';
import { useGetResourceRepositoryView } from '../hooks/useGetResourceRepositoryView';
import { usePRBranch } from '../hooks/usePRBranch';
import { getFileHistoryUrl, getFileStatusUrl } from '../utils/repository';

enum TabSelection {
  File = 'file',
  Existing = 'existing',
  DryRun = 'dryRun',
}

function isTabSelection(value: unknown): value is TabSelection {
  return value === TabSelection.File || value === TabSelection.Existing || value === TabSelection.DryRun;
}

export default function FileStatusPage() {
  const params = useParams();
  const [queryParams] = useQueryParams();
  const ref = usePRBranch();
  const tabParam = queryParams['tab'];
  const tab = isTabSelection(tabParam) ? tabParam : TabSelection.File;
  const name = params['name'] ?? '';
  const path = params['*'] ?? '';
  const file = useGetRepositoryFilesWithPathQuery({ name, path, ref });
  const { isReadOnlyRepo } = useGetResourceRepositoryView({ name });

  return (
    <Page
      navId="provisioning"
      pageNav={{
        text: `File: ${path} ${ref ? `(@${ref})` : ''}`,
      }}
    >
      <Page.Contents isLoading={file.isLoading}>
        <>
          {isFetchError(file.error) && (
            <Alert title={t('provisioning.file-status-page.title-error-loading-file', 'Error loading file')}>
              {file.error.message}
            </Alert>
          )}
          {file.isSuccess && file.data && (
            <ResourceView wrap={file.data} repo={name} repoRef={ref} tab={tab} isReadOnlyRepo={isReadOnlyRepo} />
          )}
        </>
      </Page.Contents>
    </Page>
  );
}

interface Props {
  wrap: ResourceWrapper;
  repo: string;
  repoRef?: string;
  tab: TabSelection;
  isReadOnlyRepo: boolean;
}

function ResourceView({ wrap, repo, repoRef, tab, isReadOnlyRepo }: Props) {
  const kinds = useKinds();
  const isDashboard = findKind(wrap.resource?.type?.group, wrap.resource?.type?.kind, kinds) === CORE_KINDS.dashboard;
  const existingName = wrap.resource?.existing?.metadata?.name;
  const location = useLocation();
  const [queryParams] = useQueryParams();
  const [replaceFile, replaceFileStatus] = useReplaceRepositoryFilesWithPathMutation();
  const [deleteFile, deleteFileStatus] = useDeleteRepositoryFilesWithPathMutation();

  const [jsonView, setJsonView] = useState('');

  useEffect(() => {
    switch (tab) {
      case TabSelection.Existing:
        setJsonView(JSON.stringify(wrap.resource.existing, null, 2));
        return;
      case TabSelection.DryRun:
        setJsonView(JSON.stringify(wrap.resource.dryRun, null, 2));
        return;
      case TabSelection.File:
        setJsonView(JSON.stringify(wrap.resource.file, null, 2));
        return;
    }
  }, [wrap, tab, setJsonView]);

  const tabInfo = [
    {
      value: TabSelection.File,
      label: t('provisioning.resource-view.tab-info.label.file-from-repository', 'File (from repository)'),
    },
    {
      value: TabSelection.Existing,
      label: t('provisioning.resource-view.tab-info.label.existing-from-grafana', 'Existing (from Grafana)'),
    },
    {
      value: TabSelection.DryRun,
      label: t('provisioning.resource-view.tab-info.label.dry-run-result-after-apply', 'Dry run (result after apply)'),
    },
  ];

  return (
    <div>
      <Stack>
        {isDashboard && (
          <LinkButton target={'_blank'} href={`${PROVISIONING_PREVIEW_URL}/${repo}/preview/${wrap.path}`}>
            <Trans i18nKey="provisioning.resource-view.dashboard-preview">Dashboard Preview</Trans>
          </LinkButton>
        )}
        {isDashboard && existingName && (
          <LinkButton
            target={'_blank'}
            href={locationUtil.assureBaseUrl(CORE_KINDS.dashboard.getRoute(existingName))}
            variant="secondary"
          >
            <Trans i18nKey="provisioning.resource-view.existing-dashboard">Existing dashboard</Trans>
          </LinkButton>
        )}
        <LinkButton href={CORE_KINDS.repository.getRoute(repo)} variant="secondary">
          <Trans i18nKey="provisioning.resource-view.repository">Repository</Trans>
        </LinkButton>
        {repoRef && (
          <LinkButton href={getFileStatusUrl(repo, wrap.path ?? '')} variant="secondary">
            <Trans i18nKey="provisioning.resource-view.base">Base</Trans>
          </LinkButton>
        )}
        <LinkButton href={getFileHistoryUrl(repo, wrap.path ?? '')} variant="secondary">
          <Trans i18nKey="provisioning.resource-view.history">History</Trans>
        </LinkButton>
      </Stack>

      <br />
      <br />

      <TabsBar>
        {tabInfo.map((t) => (
          <Tab
            href={urlUtil.renderUrl(location.pathname, { ...queryParams, tab: t.value })}
            key={t.value}
            label={t.label}
            active={tab === t.value}
          />
        ))}
      </TabsBar>
      <TabContent>
        <div>
          <div style={{ height: 700, marginBottom: 10 }}>
            <CodeMirrorEditor
              height="700px"
              language="json"
              aria-label={t('provisioning.resource-view.editor-label', 'Resource JSON')}
              value={jsonView}
              onChange={setJsonView}
              onBlur={setJsonView}
              onSave={setJsonView}
            />
          </div>
          <Stack alignItems="flex-end" justifyContent="end">
            <Button
              tooltip={
                isReadOnlyRepo
                  ? t('provisioning.resource-view.read-only-repo-tooltip', 'This is a read-only repository')
                  : ''
              }
              variant="primary"
              disabled={replaceFileStatus.isLoading || isReadOnlyRepo}
              onClick={() => {
                replaceFile({
                  name: repo,
                  path: wrap.path!,
                  body: JSON.parse(jsonView),
                  message: t(
                    'provisioning.resource-view.message.updated-from-repo-test-ui',
                    'updated from repo test UI'
                  ),
                });
              }}
            >
              {replaceFileStatus.isLoading
                ? t('provisioning.file-status-page.saving', 'Saving')
                : t('provisioning.file-status-page.save', 'Save')}
            </Button>
            <DeleteButton
              size="md"
              disabled={deleteFileStatus.isLoading || isReadOnlyRepo}
              onConfirm={() => {
                deleteFile({
                  name: repo,
                  path: wrap.path!,
                  message: t(
                    'provisioning.resource-view.message.removed-from-repo-test-ui',
                    'removed from repo test UI'
                  ),
                });
              }}
            />
          </Stack>
          {replaceFileStatus.isError && (
            <Alert title={t('provisioning.resource-view.title-error-saving-file', 'Error saving file')}>
              <pre>{JSON.stringify(replaceFileStatus.error)}</pre>
            </Alert>
          )}
        </div>
      </TabContent>
    </div>
  );
}
