import { type Components, type ExtraProps, toJsxRuntime } from 'hast-util-to-jsx-runtime';
import {
  type ComponentPropsWithoutRef,
  createContext,
  type MouseEvent,
  type ReactNode,
  useContext,
  useRef,
} from 'react';
import { Fragment, jsx, jsxs } from 'react/jsx-runtime';

import { textUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { type CalloutType, type Page, type ParsedMarkdown, resolveDocLink } from '@grafana/plugin-docs-parser';
import { Alert, type AlertVariant, ClipboardButton, Text, TextLink, useStyles2 } from '@grafana/ui';

import { docsContentCopied } from '../../analytics/main';

import { DocsCollapsible } from './DocsCollapsible';
import { usePluginDocs } from './PluginDocsContext';
import { YouTubeFacade } from './YouTubeFacade';
import { getDocsStyles } from './styles';
import { getCodeLanguage, getLeavingLinkHandlers, isPlainLeftClick, setPendingDocsSource } from './tracking';
import { buildDocsUrl, resolveRootRelativeUrl } from './utils';

export interface DocRenderContext {
  pages: Page[];
  page: Page;
  pathname: string;
}

type HastNode = ExtraProps['node'];
type HastRoot = ParsedMarkdown['hast'];

const DocRenderContextValue = createContext<DocRenderContext | null>(null);

function useDocRenderContext(): DocRenderContext {
  const context = useContext(DocRenderContextValue);
  if (!context) {
    throw new Error('Doc elements must be rendered through renderDocHast');
  }
  return context;
}

function classesOf(className?: string): string[] {
  return className ? className.split(/\s+/) : [];
}

function hastClasses(node: { properties?: Record<string, unknown> }): string[] {
  const className = node.properties?.className;
  return Array.isArray(className)
    ? className.map(String)
    : classesOf(typeof className === 'string' ? className : undefined);
}

function textOf(node: HastNode | HastRoot['children'][number]): string {
  if (!node) {
    return '';
  }
  if (node.type === 'text') {
    return node.value;
  }
  return 'children' in node ? node.children.map(textOf).join('') : '';
}

function withoutNode<T extends ExtraProps>({ node, ...rest }: T): Omit<T, 'node'> {
  return rest;
}

const CALLOUT_SEVERITY: Record<CalloutType, AlertVariant> = {
  note: 'info',
  tip: 'success',
  important: 'info',
  warning: 'warning',
  caution: 'error',
};

function getCalloutTitle(type: string): string | undefined {
  switch (type) {
    case 'note':
      return t('plugins.plugin-docs.callout.note', 'Note');
    case 'tip':
      return t('plugins.plugin-docs.callout.tip', 'Tip');
    case 'important':
      return t('plugins.plugin-docs.callout.important', 'Important');
    case 'warning':
      return t('plugins.plugin-docs.callout.warning', 'Warning');
    case 'caution':
      return t('plugins.plugin-docs.callout.caution', 'Caution');
    default:
      return undefined;
  }
}

function isCalloutType(type: string): type is CalloutType {
  return type in CALLOUT_SEVERITY;
}

function DocDiv(props: ComponentPropsWithoutRef<'div'> & ExtraProps) {
  const { node, className, children, ...rest } = props;
  const classes = classesOf(className);

  const calloutClass = classes.find((c) => c.startsWith('callout-'));
  if (classes.includes('callout') && calloutClass) {
    const type = calloutClass.slice('callout-'.length);
    const parserTitle = textOf(
      node?.children.find((child) => child.type === 'element' && hastClasses(child).includes('callout-title'))
    );
    return (
      <Alert
        role="note"
        severity={isCalloutType(type) ? CALLOUT_SEVERITY[type] : 'info'}
        title={getCalloutTitle(type) ?? parserTitle}
        {...rest}
      >
        {children}
      </Alert>
    );
  }

  if (classes.includes('youtube-embed')) {
    const videoId = String(node?.properties.dataVideoId ?? '');
    if (videoId) {
      const title =
        textOf(node?.children.find((child) => child.type === 'element' && child.tagName === 'a')) || videoId;
      return <YouTubeFacade videoId={videoId} title={title} />;
    }
  }

  return (
    <div className={className} {...rest}>
      {children}
    </div>
  );
}

function DocParagraph(props: ComponentPropsWithoutRef<'p'> & ExtraProps) {
  const { className, children, ...rest } = withoutNode(props);
  if (classesOf(className).includes('callout-title')) {
    return null;
  }
  return (
    <p className={className} {...rest}>
      {children}
    </p>
  );
}

function DocAnchor(props: ComponentPropsWithoutRef<'a'> & ExtraProps) {
  const { target, rel, color, href, children, ...rest } = withoutNode(props);
  const { pages, page, pathname } = useDocRenderContext();
  const tracking = usePluginDocs()?.tracking;

  if (!href) {
    return <a {...rest}>{children}</a>;
  }

  const link = resolveDocLink(href, page.file, pages);
  const markContentLink = (event: MouseEvent) => {
    if (isPlainLeftClick(event)) {
      setPendingDocsSource('content_link');
    }
  };

  switch (link.kind) {
    case 'page':
      return (
        <TextLink
          {...rest}
          href={buildDocsUrl(pathname, link.page.slug, link.suffix)}
          onClick={link.page.slug === page.slug ? undefined : markContentLink}
        >
          {children}
        </TextLink>
      );
    case 'unknown':
      return (
        <TextLink {...rest} href={buildDocsUrl(pathname, link.path, link.suffix)} onClick={markContentLink}>
          {children}
        </TextLink>
      );
    case 'fragment':
      return (
        <a {...rest} href={link.hash}>
          {children}
        </a>
      );
    case 'other':
      if (/^(https?:)?\/\//i.test(link.href)) {
        return (
          <TextLink {...rest} href={link.href} external {...getLeavingLinkHandlers(tracking, link.href, 'content')}>
            {children}
          </TextLink>
        );
      }
      if (link.href.startsWith('/')) {
        const grafanaComUrl = resolveRootRelativeUrl(link.href);
        return (
          <TextLink
            {...rest}
            href={grafanaComUrl}
            external
            {...getLeavingLinkHandlers(tracking, grafanaComUrl, 'content')}
          >
            {children}
          </TextLink>
        );
      }
      return (
        <a {...rest} href={textUtil.sanitizeUrl(link.href)}>
          {children}
        </a>
      );
  }
}

const HEADING_ELEMENTS = { h2: 'h3', h3: 'h4', h4: 'h5', h5: 'h6', h6: 'h6' } as const;

function createHeading(level: keyof typeof HEADING_ELEMENTS) {
  const element = HEADING_ELEMENTS[level];

  function DocHeading(props: ComponentPropsWithoutRef<'h2'> & ExtraProps) {
    const { id, children } = withoutNode(props);
    return (
      <Text element={element} variant={element} id={id}>
        {children ?? ''}
      </Text>
    );
  }
  DocHeading.displayName = `DocHeading(${level})`;
  return DocHeading;
}

function DocPre(props: ComponentPropsWithoutRef<'pre'> & ExtraProps) {
  const { children, ...rest } = withoutNode(props);
  const styles = useStyles2(getDocsStyles);
  const preRef = useRef<HTMLPreElement>(null);
  const docs = usePluginDocs();

  const trackCopy = () => {
    if (docs?.page) {
      docsContentCopied({
        ...docs.tracking,
        doc: docs.page.slug,
        method: 'button',
        in_code: true,
        language: getCodeLanguage(preRef.current),
      });
    }
  };

  return (
    <div className={styles.preWrapper}>
      <pre ref={preRef} {...rest}>
        {children}
      </pre>
      <ClipboardButton
        className={styles.copyButton}
        icon="copy"
        variant="secondary"
        size="sm"
        aria-label={t('plugins.plugin-docs.copy-code', 'Copy code')}
        getText={() => preRef.current?.textContent ?? ''}
        onClipboardCopy={trackCopy}
      />
    </div>
  );
}

function DocTable(props: ComponentPropsWithoutRef<'table'> & ExtraProps) {
  const { children, ...rest } = withoutNode(props);
  const styles = useStyles2(getDocsStyles);

  return (
    // a scrollable region has to be reachable by keyboard
    // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
    <div tabIndex={0} className={styles.tableWrapper}>
      <table {...rest}>{children}</table>
    </div>
  );
}

function DocImage(props: ComponentPropsWithoutRef<'img'> & ExtraProps) {
  const { alt = '', src, ...rest } = withoutNode(props);
  return <img loading="lazy" decoding="async" alt={alt} {...rest} src={src && resolveRootRelativeUrl(String(src))} />;
}

function DocVideo(props: ComponentPropsWithoutRef<'video'> & ExtraProps) {
  const { src, children, ...rest } = withoutNode(props);
  return (
    // markdown has no way to provide captions for a docs video
    // eslint-disable-next-line jsx-a11y/media-has-caption
    <video {...rest} src={src && resolveRootRelativeUrl(src)}>
      {children}
    </video>
  );
}

const components: Partial<Components> = {
  a: DocAnchor,
  details: DocsCollapsible,
  div: DocDiv,
  h2: createHeading('h2'),
  h3: createHeading('h3'),
  h4: createHeading('h4'),
  h5: createHeading('h5'),
  h6: createHeading('h6'),
  img: DocImage,
  p: DocParagraph,
  pre: DocPre,
  table: DocTable,
  video: DocVideo,
};

export function renderDocHast(tree: HastRoot, context: DocRenderContext): ReactNode {
  return (
    <DocRenderContextValue.Provider value={context}>
      {toJsxRuntime(tree, { Fragment, jsx, jsxs, passNode: true, components })}
    </DocRenderContextValue.Provider>
  );
}
