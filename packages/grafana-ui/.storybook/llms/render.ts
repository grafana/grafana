import { ComponentsManifest, DocsManifest, StoryIndex } from './types';

const GUIDES_HEADING = 'Guides';
const FALLBACK_GROUP_HEADING = 'Components';
const MAX_DESCRIPTION_LENGTH = 150;
const ELLIPSIS = '...';
const LINK_ONLY_PATTERN = /^https?:\/\/\S+$/;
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

export interface LlmsSection {
  heading: string;
  links: LinkLineInput[];
}

export interface BuildSectionsInput {
  components: ComponentsManifest;
  docs: DocsManifest;
  index: StoryIndex;
  baseUrl?: string;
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

export function buildSections({ components, docs, index, baseUrl }: BuildSectionsInput): LlmsSection[] {
  const guideLinks = Object.values(docs.docs)
    .map((doc) => ({
      title: doc.title.split('/').join(': '),
      url: pageUrl(doc.id, baseUrl),
      description: '',
    }))
    .sort(byTitle);

  const linksByGroup = new Map<string, LinkLineInput[]>();
  for (const component of Object.values(components.components)) {
    const firstStoryId = component.stories[0]?.id;
    const storyTitle = firstStoryId ? index.entries[firstStoryId]?.title : undefined;
    const group = storyTitle ? groupOfTitle(storyTitle) : FALLBACK_GROUP_HEADING;

    const links = linksByGroup.get(group) ?? [];
    links.push({
      title: component.name,
      url: pageUrl(component.id, baseUrl),
      description: truncateDescription(pickDescription(component)),
    });
    linksByGroup.set(group, links);
  }

  const componentSections = [...linksByGroup.entries()]
    .sort(([groupA], [groupB]) => groupA.localeCompare(groupB))
    .map(([heading, links]) => ({ heading, links: links.sort(byTitle) }));

  return [{ heading: GUIDES_HEADING, links: guideLinks }, ...componentSections];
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
