const CODE_SEGMENT_PATTERN = /```[\s\S]*?```|`[^`\n]+`/g;
const MASK_MARKER = '';
const MASK_PATTERN = new RegExp(`${MASK_MARKER}(\\d+)${MASK_MARKER}`, 'g');

const SIDE_EFFECT_IMPORT_PATTERN = /^import\s+['"][^'"]+['"];?[ \t]*$/gm;
const IMPORT_PATTERN = /^import\s+[\w\s{},*]+?\s+from\s+['"][^'"]+['"];?[ \t]*$/gm;
const META_TAG_PATTERN = /<Meta[\s\S]*?\/>/g;
const MDX_COMMENT_PATTERN = /\{\/\*[\s\S]*?\*\/\}/g;
const HTML_COMMENT_PATTERN = /<!--[\s\S]*?-->/g;
const ANCHOR_PATTERN = /<a\s([^>]*)>([\s\S]*?)<\/a>/gi;
const HREF_PATTERN = /href="([^"]*)"/i;
const TAG_PATTERN = /<\/?[A-Za-z][A-Za-z0-9.]*(?:\s[^>]*)?\/?>/g;

function maskCode(markdown: string): { masked: string; restore: (text: string) => string } {
  const segments: string[] = [];
  const masked = markdown.replace(CODE_SEGMENT_PATTERN, (segment) => {
    segments.push(segment);
    return `${MASK_MARKER}${segments.length - 1}${MASK_MARKER}`;
  });
  const restore = (text: string) => text.replace(MASK_PATTERN, (_match, position) => segments[Number(position)]);
  return { masked, restore };
}

function anchorToMarkdownLink(_match: string, attributes: string, text: string): string {
  const href = attributes.match(HREF_PATTERN)?.[1];
  if (!href) {
    return text;
  }
  return `[${text}](${href})`;
}

export function cleanMdx(content: string): string {
  const { masked, restore } = maskCode(content);

  const cleaned = masked
    .replace(SIDE_EFFECT_IMPORT_PATTERN, '')
    .replace(IMPORT_PATTERN, '')
    .replace(META_TAG_PATTERN, '')
    .replace(MDX_COMMENT_PATTERN, '')
    .replace(HTML_COMMENT_PATTERN, '')
    .replace(ANCHOR_PATTERN, anchorToMarkdownLink)
    .replace(TAG_PATTERN, '')
    .replace(/^[ \t]+$/gm, '')
    .replace(/\n{3,}/g, '\n\n')
    .trim();

  return restore(cleaned);
}

export function firstParagraph(markdown: string): string {
  const withoutCodeFences = markdown.replace(/```[\s\S]*?```/g, '');

  for (const block of withoutCodeFences.split(/\n\s*\n/)) {
    const text = block.trim();
    if (!text || /^(#|\||>|[-*]\s|\d+\.\s)/.test(text)) {
      continue;
    }
    return text.replace(/\s+/g, ' ');
  }

  return '';
}
