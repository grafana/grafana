import { cx } from '@emotion/css';
import { type MouseEvent, type ReactNode, useId, useMemo } from 'react';

import { t } from '@grafana/i18n';
import { type DocsTreeNode, toDocsTree, type Page } from '@grafana/plugin-docs-parser';
import { Box, ErrorBoundary, Icon, Link, Text, TextLink, useStyles2 } from '@grafana/ui';

import { usePluginDocs } from './PluginDocsContext';
import { logDocsError } from './monitoring';
import { getDocsStyles } from './styles';
import { isPlainLeftClick, setPendingDocsSource } from './tracking';
import { buildDocsUrl } from './utils';

function markNavClick(event: MouseEvent) {
  if (isPlainLeftClick(event)) {
    setPendingDocsSource('nav');
  }
}

function markBreadcrumbClick(event: MouseEvent) {
  if (isPlainLeftClick(event)) {
    setPendingDocsSource('breadcrumb');
  }
}

interface Props {
  pages: Page[];
  currentSlug?: string;
  pathname: string;
}

function PluginDocsNav({ pages, currentSlug, pathname }: Props) {
  const styles = useStyles2(getDocsStyles);
  const tree = useMemo(() => toDocsTree(pages), [pages]);

  const renderNodes = (nodes: DocsTreeNode[], className: string) => (
    <ul className={className}>
      {nodes.map((node) => {
        const active = node.page.slug === currentSlug;

        return (
          <li key={node.page.slug}>
            <Link
              href={buildDocsUrl(pathname, node.page.slug)}
              aria-current={active ? 'page' : undefined}
              onClick={active ? undefined : markNavClick}
              className={cx(styles.navLink, active && styles.navLinkActive)}
            >
              {node.title}
            </Link>
            {node.children.length > 0 && renderNodes(node.children, styles.navChildren)}
          </li>
        );
      })}
    </ul>
  );

  return renderNodes(tree, styles.navList);
}

function findTrail(nodes: DocsTreeNode[], slug: string): DocsTreeNode[] | undefined {
  for (const node of nodes) {
    if (node.page.slug === slug) {
      return [node];
    }
    const trail = findTrail(node.children, slug);
    if (trail) {
      return [node, ...trail];
    }
  }
  return undefined;
}

function DocsNavErrorBoundary({ children }: { children: ReactNode }) {
  const docs = usePluginDocs();

  return (
    <ErrorBoundary
      boundaryName="plugin-docs-nav"
      dependencies={[docs?.pages]}
      errorLogger={(error) => {
        if (docs) {
          logDocsError(error, 'Failed to render the docs navigation', docs.tracking);
        }
      }}
    >
      {({ error }) => (error ? null : children)}
    </ErrorBoundary>
  );
}

export function PluginDocsBreadcrumb(props: Required<Props>) {
  return (
    <DocsNavErrorBoundary>
      <DocsBreadcrumb {...props} />
    </DocsNavErrorBoundary>
  );
}

function DocsBreadcrumb({ pages, currentSlug, pathname }: Required<Props>) {
  const styles = useStyles2(getDocsStyles);
  const trail = useMemo(() => findTrail(toDocsTree(pages), currentSlug) ?? [], [pages, currentSlug]);

  if (trail.length < 2) {
    return null;
  }

  return (
    <nav aria-label={t('plugins.plugin-docs.breadcrumb-label', 'Documentation breadcrumb')}>
      <ol className={styles.breadcrumb}>
        {trail.map((node, index) => (
          <li key={node.page.slug}>
            {index > 0 && <Icon name="angle-right" size="sm" aria-hidden />}
            {index === trail.length - 1 ? (
              <span aria-current="page">{node.title}</span>
            ) : (
              <TextLink
                href={buildDocsUrl(pathname, node.page.slug)}
                onClick={markBreadcrumbClick}
                color="secondary"
                inline={false}
              >
                {node.title}
              </TextLink>
            )}
          </li>
        ))}
      </ol>
    </nav>
  );
}

export function PluginDocsNavBox() {
  return (
    <DocsNavErrorBoundary>
      <DocsNavBox />
    </DocsNavErrorBoundary>
  );
}

function DocsNavBox() {
  const styles = useStyles2(getDocsStyles);
  const headingId = useId();
  const docs = usePluginDocs();

  if (!docs?.pages) {
    return null;
  }

  return (
    <Box borderRadius="lg" padding={2} borderColor="medium" borderStyle="solid">
      <nav aria-labelledby={headingId}>
        <div className={styles.navHeading}>
          <Text element="h2" variant="h4" id={headingId}>
            {t('plugins.plugin-docs.nav-heading', 'Documentation')}
          </Text>
          {docs.isInstalled && (
            <Text element="p" variant="bodySmall" color="secondary">
              {t('plugins.plugin-docs.nav-version', 'Version {{version}}', { version: docs.version })}
            </Text>
          )}
        </div>
        <PluginDocsNav pages={docs.pages} currentSlug={docs.page?.slug} pathname={docs.pathname} />
      </nav>
    </Box>
  );
}
