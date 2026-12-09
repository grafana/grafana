import { css } from '@emotion/css';
import { useMemo, useRef } from 'react';
import { useLocation } from 'react-router-dom-v5-compat';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { type Page, parseMarkdown } from '@grafana/plugin-docs-parser';
import { Alert, Text, TextLink, useStyles2 } from '@grafana/ui';

import { useHashTargetOpener } from './DocsCollapsible';
import { renderDocHast } from './renderDocHast';
import { getGrafanaComDocsUrl } from './utils';

interface Props {
  page: Page;
  pages: Page[];
  assetBaseUrl: string;
  pluginId: string;
  pluginName: string;
}

export default function PluginDocsContent({ page, pages, assetBaseUrl, pluginId, pluginName }: Props) {
  const styles = useStyles2(getStyles);
  const { pathname, hash } = useLocation();
  const containerRef = useRef<HTMLDivElement>(null);

  const parsed = useMemo(() => {
    try {
      return parseMarkdown(page.content ?? '', {
        assetBaseUrl,
        file: page.file,
        snippetValues: { pluginName, pluginId },
      });
    } catch (error) {
      console.error('Failed to parse plugin documentation page', error);
      return null;
    }
  }, [page, assetBaseUrl, pluginId, pluginName]);

  const rendered = useMemo(
    () => (parsed ? renderDocHast(parsed.hast, { pages, page, pathname }) : null),
    [parsed, pages, page, pathname]
  );

  useHashTargetOpener(containerRef, page.slug, hash);

  if (!rendered) {
    return (
      <Alert severity="error" title={t('plugins.plugin-docs.error.title', 'Failed to load the documentation')}>
        <TextLink href={getGrafanaComDocsUrl(pluginId)} external>
          {t('plugins.plugin-docs.grafana-com-link', 'View the documentation on grafana.com')}
        </TextLink>
      </Alert>
    );
  }

  return (
    <div ref={containerRef} className={styles.wrapper} data-testid={selectors.pages.PluginPage.docsContent}>
      <Text element="h2" variant="h2">
        {page.title}
      </Text>
      {rendered}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  wrapper: css({
    '& > h2': {
      marginBottom: theme.spacing(2),
    },
  }),
});
