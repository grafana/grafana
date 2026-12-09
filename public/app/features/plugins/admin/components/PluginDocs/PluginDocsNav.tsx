import { cx } from '@emotion/css';
import { type MouseEvent, useId, useMemo } from 'react';

import { t } from '@grafana/i18n';
import { type DocsTreeNode, toDocsTree, type Page } from '@grafana/plugin-docs-parser';
import { Box, Link, Text, useStyles2 } from '@grafana/ui';

import { usePluginDocs } from './PluginDocsContext';
import { getDocsStyles } from './styles';
import { isPlainLeftClick, setPendingDocsSource } from './tracking';
import { buildDocsUrl } from './utils';

function markNavClick(event: MouseEvent) {
  if (isPlainLeftClick(event)) {
    setPendingDocsSource('nav');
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

export function PluginDocsNavBox() {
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
