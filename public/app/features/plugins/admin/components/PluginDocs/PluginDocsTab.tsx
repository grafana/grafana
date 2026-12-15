import { cx } from '@emotion/css';
import { lazy, Suspense, useEffect } from 'react';
import { useLocation } from 'react-router-dom-v5-compat';

import { t } from '@grafana/i18n';
import { isSupportedManifest } from '@grafana/plugin-docs-parser';
import { Alert, LoadingPlaceholder, TextLink, useStyles2 } from '@grafana/ui';

import { type DocsVersion } from '../../hooks/useDocsVersion';

import { usePluginDocs } from './PluginDocsContext';
import { PluginDocsBreadcrumb, PluginDocsNavBox } from './PluginDocsNav';
import { getDocsStyles } from './styles';
import { buildDocsUrl, DOC_PAGE_PARAM, getGrafanaComDocsUrl } from './utils';

const PluginDocsContent = lazy(() => import('./PluginDocsContent'));

type Props = DocsVersion & {
  pluginId: string;
  pluginName: string;
  /** Show the page list above the content, for when the details panel that normally holds it is hidden */
  showNav?: boolean;
};

export function PluginDocsTab({ kind, pluginId, pluginName, showNav = false }: Props) {
  if (kind !== 'newer-only') {
    return <PluginDocsViewer pluginId={pluginId} pluginName={pluginName} showNav={showNav} />;
  }

  return (
    <Alert
      severity="info"
      title={t('plugins.plugin-docs.newer-only.title', 'Documentation is available for a newer version of this plugin')}
    >
      <TextLink href={`https://grafana.com/grafana/plugins/${encodeURIComponent(pluginId)}/`} external>
        {t('plugins.plugin-docs.newer-only.link', 'View the documentation on grafana.com')}
      </TextLink>
    </Alert>
  );
}

function GrafanaComLink({ pluginId }: { pluginId: string }) {
  return (
    <TextLink href={getGrafanaComDocsUrl(pluginId)} external>
      {t('plugins.plugin-docs.grafana-com-link', 'View the documentation on grafana.com')}
    </TextLink>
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

  useEffect(() => {
    if (!hash) {
      scrollToTop();
    }
  }, [currentSlug, doc, hash]);

  if (!docs) {
    throw new Error('PluginDocsTab must be rendered inside a PluginDocsProvider');
  }
  const { loading, error, value, pages, page, pathname } = docs;

  if (loading) {
    return <LoadingPlaceholder text={t('plugins.plugin-docs.loading', 'Loading documentation...')} />;
  }

  if (error) {
    return (
      <Alert severity="error" title={t('plugins.plugin-docs.error.title', 'Failed to load the documentation')}>
        <GrafanaComLink pluginId={pluginId} />
      </Alert>
    );
  }

  if (!value || (!pages && isSupportedManifest(value.manifest))) {
    return (
      <Alert
        severity="info"
        title={t('plugins.plugin-docs.empty.title', 'No documentation is available for this version')}
      >
        <GrafanaComLink pluginId={pluginId} />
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
        <GrafanaComLink pluginId={pluginId} />
      </Alert>
    );
  }

  return (
    <div className={styles.layout}>
      {showNav && <PluginDocsNavBox />}
      {page && <PluginDocsBreadcrumb pages={pages} currentSlug={page.slug} pathname={pathname} />}
      <div className={cx('markdown-html', styles.content)}>
        {page ? (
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
