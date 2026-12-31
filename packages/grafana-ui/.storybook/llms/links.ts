import { maskCode } from './clean-mdx';

const MARKDOWN_LINK_PATTERN = /\[([^\]]*)\]\(([^)\s]+)\)/g;
const STORYBOOK_LINK_PATTERN = /^(?:\/?\?path=)?\/(?:docs|story)\/([a-z0-9-]+?)--([a-z0-9-]+)(?:#\S*)?$/i;

export function rewriteStorybookLinks(
  markdown: string,
  pageIds: ReadonlySet<string>,
  toPageLink: (pageId: string) => string
): string {
  const { masked, restore } = maskCode(markdown);

  const rewritten = masked.replace(MARKDOWN_LINK_PATTERN, (link, text: string, target: string) => {
    const storybookLink = target.match(STORYBOOK_LINK_PATTERN);
    if (!storybookLink) {
      return link;
    }

    const [, componentId, suffix] = storybookLink;
    const pageId = [componentId, `${componentId}--${suffix}`].find((candidate) => pageIds.has(candidate));
    return pageId ? `[${text}](${toPageLink(pageId)})` : text;
  });

  return restore(rewritten);
}
