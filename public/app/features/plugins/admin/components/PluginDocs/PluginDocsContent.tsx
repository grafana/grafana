import { css } from '@emotion/css';
import { type ClipboardEvent, useEffect, useMemo, useRef } from 'react';
import { useLocation } from 'react-router-dom-v5-compat';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { type Page, parseMarkdown } from '@grafana/plugin-docs-parser';
import { Alert, Text, TextLink, useStyles2 } from '@grafana/ui';

import { docsContentCopied, docsPageViewed, docsStateShown } from '../../analytics/main';

import { useHashTargetOpener } from './DocsCollapsible';
import { usePluginDocs } from './PluginDocsContext';
import { logDocsError } from './monitoring';
import { renderDocHast } from './renderDocHast';
import { getCodeLanguage, getLeavingLinkHandlers, takePendingDocsSource } from './tracking';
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
  const { pathname, search, hash } = useLocation();
  const containerRef = useRef<HTMLDivElement>(null);

  const { parsed, parseError } = useMemo(() => {
    try {
      const result = parseMarkdown(page.content ?? '', {
        assetBaseUrl,
        file: page.file,
        snippetValues: { pluginName, pluginId },
      });
      return { parsed: result, parseError: undefined };
    } catch (error) {
      return { parsed: null, parseError: error };
    }
  }, [page, assetBaseUrl, pluginId, pluginName]);

  const rendered = useMemo(
    () => (parsed ? renderDocHast(parsed.hast, { pages, page, pathname }) : null),
    [parsed, pages, page, pathname]
  );

  useHashTargetOpener(containerRef, page.slug, hash);

  const docs = usePluginDocs();
  useEffect(() => {
    if (!docs) {
      return;
    }
    if (!parseError) {
      docs.reportOnce(`page:${page.slug}`, () => {
        docsPageViewed({ ...docs.tracking, doc: page.slug, source: takePendingDocsSource() });
      });
    } else {
      docs.reportOnce(`state:load_error:${page.slug}`, () => {
        takePendingDocsSource();
        docsStateShown({ ...docs.tracking, state: 'load_error' });
        logDocsError(parseError, 'Failed to parse a docs page', docs.tracking, page.slug);
      });
    }
  }, [docs, parseError, page.slug]);

  // a click on a link that resolves to the page already shown leaves a source no page view took
  useEffect(() => {
    takePendingDocsSource();
  }, [search]);

  const onCopy = (event: ClipboardEvent) => {
    // the copy button's fallback copies through a temporary textarea, whose copy event bubbles up here
    if (!docs || event.target instanceof HTMLTextAreaElement) {
      return;
    }
    const selection = window.getSelection();
    if (!selection || !selection.toString()) {
      return;
    }
    const anchor = selection.anchorNode instanceof Element ? selection.anchorNode : selection.anchorNode?.parentElement;
    const codeBlock = anchor?.closest('pre, code') ?? null;
    docsContentCopied({
      ...docs.tracking,
      doc: page.slug,
      method: 'selection',
      in_code: Boolean(codeBlock),
      language: getCodeLanguage(codeBlock?.closest('pre') ?? codeBlock),
    });
  };

  if (!rendered) {
    const grafanaComDocsUrl = getGrafanaComDocsUrl(pluginId);
    return (
      <Alert severity="error" title={t('plugins.plugin-docs.error.title', 'Failed to load the documentation')}>
        <TextLink
          href={grafanaComDocsUrl}
          external
          {...getLeavingLinkHandlers(docs?.tracking, grafanaComDocsUrl, 'alert')}
        >
          {t('plugins.plugin-docs.grafana-com-link', 'View the documentation on grafana.com')}
        </TextLink>
      </Alert>
    );
  }

  return (
    <div
      ref={containerRef}
      className={styles.wrapper}
      onCopy={onCopy}
      data-testid={selectors.pages.PluginPage.docsContent}
    >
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
