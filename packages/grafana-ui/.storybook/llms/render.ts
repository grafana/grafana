import { cleanMdx, firstParagraph } from './clean-mdx';
import {
  ComponentManifestEntry,
  ComponentsManifest,
  DocgenProp,
  DocsManifest,
  DocsManifestEntry,
  StoryIndex,
} from './types';

const GUIDES_HEADING = 'Guides';
const FALLBACK_GROUP_HEADING = 'Components';
const MAX_DESCRIPTION_LENGTH = 150;
const ELLIPSIS = '...';
const LINK_ONLY_PATTERN = /^https?:\/\/\S+$/;
const ABSOLUTE_IMPORT_PATTERN = /import\("\/[^"]*"\)/g;
const MAX_ENUM_VALUES_SHOWN = 12;
const UNFINISHED_LINK_AT_END_PATTERN = /\[[^\]]*(\](\([^)]*)?)?$/;

export interface DescribedEntry {
  description?: string;
  reactDocgenTypescript?: { description?: string };
}

export interface LinkLineInput {
  title: string;
  url: string;
  description: string;
}

export function truncateDescription(text: string, maxLength = MAX_DESCRIPTION_LENGTH): string {
  const singleLine = text.replace(/\s+/g, ' ').trim();
  if (singleLine.length <= maxLength) {
    return singleLine;
  }

  let cut = singleLine.slice(0, maxLength - ELLIPSIS.length);

  const backtickCount = cut.split('`').length - 1;
  if (backtickCount % 2 === 1) {
    cut = cut.slice(0, cut.lastIndexOf('`'));
  }

  cut = cut.replace(UNFINISHED_LINK_AT_END_PATTERN, '');

  return `${cut.trimEnd()}${ELLIPSIS}`;
}

export function renderLinkLine({ title, url, description }: LinkLineInput): string {
  const link = `- [${title}](${url})`;
  if (!description) {
    return link;
  }
  return `${link}: ${description}`;
}

export function dedupeTitles(titles: string[]): string[] {
  const timesSeen = new Map<string, number>();

  return titles.map((title) => {
    const count = (timesSeen.get(title) ?? 0) + 1;
    timesSeen.set(title, count);
    if (count === 1) {
      return title;
    }
    return `${title} (${count})`;
  });
}

export function pickDescription(entry: DescribedEntry): string {
  const candidates = [entry.description, entry.reactDocgenTypescript?.description];

  for (const candidate of candidates) {
    const trimmed = candidate?.trim();
    if (!trimmed || LINK_ONLY_PATTERN.test(trimmed)) {
      continue;
    }
    return trimmed.split(/\n\s*\n/)[0].trim();
  }

  return '';
}

export interface SectionLink extends LinkLineInput {
  pageId?: string;
}

export interface LlmsSection {
  heading: string;
  links: SectionLink[];
}

export interface BuildSectionsInput {
  components: ComponentsManifest;
  docs: DocsManifest;
  index: StoryIndex;
  baseUrl?: string;
  guidance?: ReadonlyMap<string, string>;
}

export interface RenderLlmsTxtInput {
  title: string;
  summary: string;
  sections: LlmsSection[];
}

export function pageUrl(pageId: string, baseUrl = ''): string {
  const path = `llms/${pageId}.md`;
  if (!baseUrl) {
    return path;
  }
  return `${baseUrl.replace(/\/+$/, '')}/${path}`;
}

function byTitle(a: LinkLineInput, b: LinkLineInput): number {
  return a.title.localeCompare(b.title);
}

function groupOfTitle(storyTitle: string): string {
  return storyTitle.split('/')[0];
}

function guideTitle(doc: DocsManifestEntry): string {
  return doc.title.split('/').join(': ');
}

export function renderGuidePage(doc: DocsManifestEntry): string {
  const cleaned = cleanMdx(doc.content);
  if (cleaned.startsWith('# ')) {
    return `${cleaned}\n`;
  }
  return `# ${guideTitle(doc)}\n\n${cleaned}\n`;
}

export function buildSections({ components, docs, index, baseUrl, guidance }: BuildSectionsInput): LlmsSection[] {
  const guideLinks = Object.values(docs.docs)
    .map((doc) => ({
      title: guideTitle(doc),
      url: pageUrl(doc.id, baseUrl),
      description: truncateDescription(firstParagraph(cleanMdx(doc.content))),
      pageId: doc.id,
    }))
    .sort(byTitle);

  const linksByGroup = new Map<string, SectionLink[]>();
  for (const component of Object.values(components.components)) {
    const firstStoryId = component.stories[0]?.id;
    const storyTitle = firstStoryId ? index.entries[firstStoryId]?.title : undefined;
    const group = storyTitle ? groupOfTitle(storyTitle) : FALLBACK_GROUP_HEADING;

    const links = linksByGroup.get(group) ?? [];
    links.push({
      title: component.name,
      url: pageUrl(component.id, baseUrl),
      description: truncateDescription(pickDescription(component) || firstParagraph(guidance?.get(component.id) ?? '')),
      pageId: component.id,
    });
    linksByGroup.set(group, links);
  }

  const componentSections = [...linksByGroup.entries()]
    .sort(([groupA], [groupB]) => groupA.localeCompare(groupB))
    .map(([heading, links]) => ({ heading, links: links.sort(byTitle) }));

  return [{ heading: GUIDES_HEADING, links: guideLinks }, ...componentSections];
}

export interface RenderLlmsFullTxtInput {
  title: string;
  summary: string;
  pages: string[];
}

function codeBlock(code: string): string {
  return `\`\`\`tsx\n${code}\n\`\`\``;
}

function toTableCell(text: string): string {
  return text.replace(/\s+/g, ' ').trim().replace(/\|/g, '\\|');
}

function hideAbsolutePath(importExpression: string): string {
  const packageName = importExpression.match(/.*node_modules\/((?:@[^/"]+\/)?[^/"]+)/)?.[1];
  return `import("${packageName ?? '...'}")`;
}

function formatPropType(type: DocgenProp['type']): string {
  if (!type) {
    return '';
  }
  if (type.name === 'enum' && type.value?.length) {
    const values = type.value.map(({ value }) => value);
    if (values.length <= MAX_ENUM_VALUES_SHOWN) {
      return values.join(' | ');
    }
    const hiddenCount = values.length - MAX_ENUM_VALUES_SHOWN;
    return `${values.slice(0, MAX_ENUM_VALUES_SHOWN).join(' | ')} | ... (${hiddenCount} more)`;
  }
  return type.name.replace(ABSOLUTE_IMPORT_PATTERN, hideAbsolutePath);
}

function renderPropRow(prop: DocgenProp): string {
  const type = toTableCell(formatPropType(prop.type));
  const defaultValue = prop.defaultValue ? toTableCell(prop.defaultValue.value) : '';
  const cells = [
    `\`${prop.name}\``,
    type ? `\`${type}\`` : '',
    prop.required ? 'yes' : 'no',
    defaultValue ? `\`${defaultValue}\`` : '',
    toTableCell(prop.description ?? ''),
  ];
  return `| ${cells.join(' | ')} |`;
}

function renderPropsTable(props: DocgenProp[]): string {
  return [
    '| Prop | Type | Required | Default | Description |',
    '| --- | --- | --- | --- | --- |',
    ...props.map(renderPropRow),
  ].join('\n');
}

function renderGuidance(guidance: string): string {
  const withoutTitle = guidance.replace(/^# .*\n?/, '').trim();
  if (!withoutTitle) {
    return '';
  }
  return `## Guidance\n\n${demoteHeadings(withoutTitle)}`;
}

export function renderComponentPage(component: ComponentManifestEntry, guidance?: string): string {
  const blocks = [`# ${component.name}`];

  const description = pickDescription(component);
  if (description) {
    blocks.push(description);
  }

  const guidanceBlock = guidance ? renderGuidance(guidance) : '';
  if (guidanceBlock) {
    blocks.push(guidanceBlock);
  }

  if (component.import) {
    blocks.push(`## Import\n\n${codeBlock(component.import)}`);
  }

  const props = Object.values(component.reactDocgenTypescript?.props ?? {});
  if (props.length > 0) {
    blocks.push(`## Props\n\n${renderPropsTable(props)}`);
  }

  if (component.stories.length > 0) {
    const examples = component.stories.map((story) => `### ${story.name}\n\n${codeBlock(story.snippet)}`);
    blocks.push(`## Examples\n\n${examples.join('\n\n')}`);
  }

  return `${blocks.join('\n\n')}\n`;
}

export function demoteHeadings(markdown: string): string {
  let insideCodeFence = false;

  return markdown
    .split('\n')
    .map((line) => {
      if (line.startsWith('```')) {
        insideCodeFence = !insideCodeFence;
        return line;
      }
      if (insideCodeFence) {
        return line;
      }
      if (!/^#{1,5}\s/.test(line)) {
        return line;
      }
      return `#${line}`;
    })
    .join('\n');
}

export function renderLlmsFullTxt({ title, summary, pages }: RenderLlmsFullTxtInput): string {
  const body = pages.map((page) => demoteHeadings(page.trim())).join('\n\n---\n\n');
  return `# ${title}\n\n> ${summary}\n\n${body}\n`;
}

export function renderLlmsTxt({ title, summary, sections }: RenderLlmsTxtInput): string {
  const lines = [`# ${title}`, '', `> ${summary}`, ''];

  for (const { heading, links } of sections) {
    if (links.length === 0) {
      continue;
    }
    const uniqueTitles = dedupeTitles(links.map((link) => link.title));
    lines.push(
      `## ${heading}`,
      '',
      ...links.map((link, position) => renderLinkLine({ ...link, title: uniqueTitles[position] })),
      ''
    );
  }

  return lines.join('\n');
}
