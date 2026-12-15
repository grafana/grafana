import { cx } from '@emotion/css';
import { lazy, Suspense, useEffect, useRef } from 'react';
import { useLocation } from 'react-router-dom-v5-compat';

import { t } from '@grafana/i18n';
import { DOCS_INDEX_SLUG, isSupportedManifest } from '@grafana/plugin-docs-parser';
import { Alert, ErrorBoundary, LoadingPlaceholder, TextLink, useStyles2 } from '@grafana/ui';

import { docsStateShown } from '../../analytics/main';
import { type DocsEventBase, type DocsState } from '../../analytics/types';
import { type DocsVersion } from '../../hooks/useDocsVersion';

import { type PluginDocsState, usePluginDocs } from './PluginDocsContext';
import { PluginDocsBreadcrumb, PluginDocsNavBox } from './PluginDocsNav';
import { logDocsError, logDocsState } from './monitoring';
import { getDocsStyles } from './styles';
import { getLeavingLinkHandlers, takePendingDocsSource } from './tracking';
import { buildDocsUrl, DOC_PAGE_PARAM, getGrafanaComDocsUrl } from './utils';

const PluginDocsContent = lazy(() => import('./PluginDocsContent'));

type Props = DocsVersion & {
  pluginId: string;
  pluginName: string;
  tracking: DocsEventBase;
  /** Show the page list above the content, for when the details panel that normally holds it is hidden */
  showNav?: boolean;
};

export function PluginDocsTab({ kind, pluginId, pluginName, tracking, showNav = false }: Props) {
  if (kind !== 'newer-only') {
    return <PluginDocsViewer pluginId={pluginId} pluginName={pluginName} showNav={showNav} />;
  }

  return <NewerOnlyAlert pluginId={pluginId} tracking={tracking} />;
}

function NewerOnlyAlert({ pluginId, tracking }: { pluginId: string; tracking: DocsEventBase }) {
  const reportedFor = useRef<string | undefined>(undefined);
  const href = `https://grafana.com/grafana/plugins/${encodeURIComponent(pluginId)}/`;
  const reportKey = `${tracking.plugin_id}|${tracking.version}`;

  useEffect(() => {
    if (reportedFor.current !== reportKey) {
      reportedFor.current = reportKey;
      takePendingDocsSource();
      docsStateShown({ ...tracking, state: 'newer_only' });
    }
  }, [reportKey, tracking]);

  return (
    <Alert
      severity="info"
      title={t('plugins.plugin-docs.newer-only.title', 'Documentation is available for a newer version of this plugin')}
    >
      <TextLink href={href} external {...getLeavingLinkHandlers(tracking, href, 'alert')}>
        {t('plugins.plugin-docs.newer-only.link', 'View the documentation on grafana.com')}
      </TextLink>
    </Alert>
  );
}

function getShownState({ loading, error, value, pages, page }: PluginDocsState): DocsState | undefined {
  if (loading) {
    return undefined;
  }
  if (error) {
    return 'load_error';
  }
  if (!value || (!pages && isSupportedManifest(value.manifest))) {
    return 'manifest_missing';
  }
  if (!pages) {
    return 'unsupported_schema';
  }
  return page ? undefined : 'page_not_found';
}

function GrafanaComLink({ pluginId, tracking }: { pluginId: string; tracking: DocsEventBase }) {
  const href = getGrafanaComDocsUrl(pluginId);
  return (
    <TextLink href={href} external {...getLeavingLinkHandlers(tracking, href, 'alert')}>
      {t('plugins.plugin-docs.grafana-com-link', 'View the documentation on grafana.com')}
    </TextLink>
  );
}

function LoadErrorAlert({ pluginId, tracking }: { pluginId: string; tracking: DocsEventBase }) {
  return (
    <Alert severity="error" title={t('plugins.plugin-docs.error.title', 'Failed to load the documentation')}>
      <GrafanaComLink pluginId={pluginId} tracking={tracking} />
    </Alert>
  );
}

function scrollToTop() {
  document.documentElement.scrollTop = 0;
  // above a docked sidebar the page scrolls inside its card instead of the document
  document.querySelectorAll<HTMLElement>('[data-page-card]').forEach((card) => {
    card.scrollTop = 0;
  });
}

interface ViewerProps {
  pluginId: string;
  pluginName: string;
  showNav: boolean;
}

function PluginDocsViewer({ pluginId, pluginName, showNav }: ViewerProps) {
  const styles = useStyles2(getDocsStyles);
  const { search, hash } = useLocation();
  const doc = new URLSearchParams(search).get(DOC_PAGE_PARAM);
  const docs = usePluginDocs();
  const currentSlug = docs?.page?.slug;
  const shownState = docs ? getShownState(docs) : undefined;

  useEffect(() => {
    if (!hash) {
      scrollToTop();
    }
  }, [currentSlug, doc, hash]);

  useEffect(() => {
    if (!docs || !shownState) {
      return;
    }
    const requestedDoc = doc ?? DOCS_INDEX_SLUG;
    docs.reportOnce(`state:${shownState}:${requestedDoc}`, () => {
      const source = takePendingDocsSource();
      if (shownState === 'page_not_found') {
        docsStateShown({ ...docs.tracking, state: shownState, doc: requestedDoc, source });
      } else {
        docsStateShown({ ...docs.tracking, state: shownState });
      }
      logDocsState(shownState, docs.tracking, docs);
    });
  }, [docs, shownState, doc]);

  if (!docs) {
    throw new Error('PluginDocsTab must be rendered inside a PluginDocsProvider');
  }
  const { loading, error, value, pages, page, pathname } = docs;

  if (loading) {
    return <LoadingPlaceholder text={t('plugins.plugin-docs.loading', 'Loading documentation...')} />;
  }

  if (error) {
    return <LoadErrorAlert pluginId={pluginId} tracking={docs.tracking} />;
  }

  if (!value || (!pages && isSupportedManifest(value.manifest))) {
    return (
      <Alert
        severity="info"
        title={t('plugins.plugin-docs.empty.title', 'No documentation is available for this version')}
      >
        <GrafanaComLink pluginId={pluginId} tracking={docs.tracking} />
      </Alert>
    );
  }

  if (!pages) {
    return (
      <Alert
        severity="info"
        title={t(
          'plugins.plugin-docs.unsupported.title',
          'This documentation needs a newer version of Grafana to be shown here'
        )}
      >
        <GrafanaComLink pluginId={pluginId} tracking={docs.tracking} />
      </Alert>
    );
  }

  return (
    <div className={styles.layout}>
      {showNav && <PluginDocsNavBox />}
      {page && <PluginDocsBreadcrumb pages={pages} currentSlug={page.slug} pathname={pathname} />}
      <div className={cx('markdown-html', styles.content)}>
        {page ? (
          <ErrorBoundary
            boundaryName="plugin-docs-content"
            dependencies={[page.slug]}
            errorLogger={(boundaryError) =>
              logDocsError(boundaryError, 'Failed to render a docs page', docs.tracking, page.slug)
            }
            onError={() =>
              docs.reportOnce(`state:load_error:${page.slug}`, () => {
                takePendingDocsSource();
                docsStateShown({ ...docs.tracking, state: 'load_error' });
              })
            }
          >
            {({ error: renderError }) =>
              renderError ? (
                <LoadErrorAlert pluginId={pluginId} tracking={docs.tracking} />
              ) : (
                <Suspense
                  fallback={<LoadingPlaceholder text={t('plugins.plugin-docs.loading', 'Loading documentation...')} />}
                >
                  <PluginDocsContent
                    page={page}
                    pages={pages}
                    assetBaseUrl={value.assetBaseUrl}
                    pluginId={pluginId}
                    pluginName={pluginName}
                  />
                </Suspense>
              )
            }
          </ErrorBoundary>
        ) : (
          <Alert severity="warning" title={t('plugins.plugin-docs.not-found.title', 'Page not found')}>
            <TextLink href={buildDocsUrl(pathname)}>
              {t('plugins.plugin-docs.not-found.link', 'Go to the documentation home')}
            </TextLink>
          </Alert>
        )}
      </div>
    </div>
  );
}
