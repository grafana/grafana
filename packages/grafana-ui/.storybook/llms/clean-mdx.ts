const CODE_SEGMENT_PATTERN = /```[\s\S]*?```|`[^`\n]+`|<code>[\s\S]*?<\/code>/g;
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
const STRONG_TAG_PATTERN = /<(strong|b)>([\s\S]*?)<\/\1>/gi;
const LINE_BREAK_PATTERN = /<br\s*\/?>/gi;
const IMAGE_PATTERN = /!\[[^\]]*\]\([^)]*\)/g;
const EXPRESSION_LINE_PATTERN = /^[ \t]*\{[^{}\n]*\}[ \t]*$/gm;

const TABLE_PATTERN = /<table[\s\S]*?<\/table>/gi;
const TABLE_ROW_PATTERN = /<tr[\s\S]*?<\/tr>/gi;
const TABLE_CELL_PATTERN = /<t[hd]\b[^>]*>([\s\S]*?)<\/t[hd]>/gi;

const COMPONENT_AT_LINE_START_PATTERN = /^[ \t]*<([A-Z][\w.]*)/gm;
const LAYOUT_COMPONENTS_TO_UNWRAP = new Set(['Stack', 'Fragment']);

export function maskCode(markdown: string): { masked: string; restore: (text: string) => string } {
  const segments: string[] = [];
  const masked = markdown.replace(CODE_SEGMENT_PATTERN, (segment) => {
    const isCodeTag = segment.startsWith('<code>');
    segments.push(
      isCodeTag ? `\`${segment.slice('<code>'.length, -'</code>'.length).replace(/\s+/g, ' ').trim()}\`` : segment
    );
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

function readTag(text: string, start: number): { end: number; selfClosing: boolean } | undefined {
  let braceDepth = 0;
  let quote = '';

  for (let position = start + 1; position < text.length; position++) {
    const char = text[position];
    if (quote) {
      if (char === quote) {
        quote = '';
      }
      continue;
    }
    if (char === '"' || char === "'" || char === '`') {
      quote = char;
    } else if (char === '{') {
      braceDepth += 1;
    } else if (char === '}') {
      braceDepth -= 1;
    } else if (char === '>' && braceDepth === 0) {
      return { end: position + 1, selfClosing: text[position - 1] === '/' };
    }
  }

  return undefined;
}

function findComponentEnd(text: string, start: number, name: string): number | undefined {
  const opening = readTag(text, start);
  if (!opening) {
    return undefined;
  }
  if (opening.selfClosing) {
    return opening.end;
  }

  const escapedName = name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const sameNameTag = new RegExp(`<(/?)${escapedName}(?=[\\s>/])`, 'g');
  sameNameTag.lastIndex = opening.end;

  let depth = 1;
  for (let match = sameNameTag.exec(text); match; match = sameNameTag.exec(text)) {
    if (match[1]) {
      depth -= 1;
      if (depth === 0) {
        const closingEnd = text.indexOf('>', match.index);
        return closingEnd === -1 ? undefined : closingEnd + 1;
      }
      continue;
    }

    const nested = readTag(text, match.index);
    if (!nested) {
      return undefined;
    }
    if (!nested.selfClosing) {
      depth += 1;
    }
    sameNameTag.lastIndex = nested.end;
  }

  return undefined;
}

function removeComponentBlocks(text: string): string {
  let result = '';
  let cursor = 0;

  for (const match of text.matchAll(COMPONENT_AT_LINE_START_PATTERN)) {
    const [lineStart, name] = match;
    if (match.index < cursor || LAYOUT_COMPONENTS_TO_UNWRAP.has(name)) {
      continue;
    }
    const end = findComponentEnd(text, match.index + lineStart.lastIndexOf('<'), name);
    if (end === undefined) {
      continue;
    }
    result += text.slice(cursor, match.index);
    cursor = end;
  }

  return result + text.slice(cursor);
}

function htmlTableToMarkdown(table: string, restore: (text: string) => string): string {
  const toCellText = (cellHtml: string) =>
    restore(
      cellHtml
        .replace(/<\/p>\s*<p\b/gi, '; <p')
        .replace(/<[^>]+>/g, ' ')
        .replace(/\s+/g, ' ')
        .replace(/ ;/g, ';')
        .trim()
    ).replace(/\|/g, '\\|');

  const rows = [...table.matchAll(TABLE_ROW_PATTERN)]
    .map(([row]) => [...row.matchAll(TABLE_CELL_PATTERN)].map(([, cellHtml]) => toCellText(cellHtml)))
    .filter((cells) => cells.length > 0);
  if (rows.length === 0) {
    return '';
  }

  const width = Math.max(...rows.map((cells) => cells.length));
  const [header, ...body] = rows.map((cells) => [...cells, ...Array<string>(width - cells.length).fill('')]);
  const toLine = (cells: string[]) => `| ${cells.join(' | ')} |`;

  return [toLine(header), toLine(Array<string>(width).fill('---')), ...body.map(toLine)].join('\n');
}

const HEADING_PATTERN = /^(#{1,6})\s+\S/;

function findEmptyHeading(lines: string[]): number {
  for (let position = 0; position < lines.length; position++) {
    const heading = lines[position].match(HEADING_PATTERN);
    if (!heading) {
      continue;
    }

    const nextLine = lines.slice(position + 1).find((line) => line.trim() !== '');
    if (nextLine === undefined) {
      return position;
    }

    const nextHeading = nextLine.match(HEADING_PATTERN);
    if (nextHeading && nextHeading[1].length <= heading[1].length) {
      return position;
    }
  }

  return -1;
}

function removeEmptyHeadings(text: string): string {
  const lines = text.split('\n');

  for (let emptyAt = findEmptyHeading(lines); emptyAt !== -1; emptyAt = findEmptyHeading(lines)) {
    lines.splice(emptyAt, 1);
  }

  return lines.join('\n');
}

export function cleanMdx(content: string): string {
  const { masked, restore } = maskCode(content);

  const withoutDemos = removeComponentBlocks(
    masked
      .replace(SIDE_EFFECT_IMPORT_PATTERN, '')
      .replace(IMPORT_PATTERN, '')
      .replace(META_TAG_PATTERN, '')
      .replace(MDX_COMMENT_PATTERN, '')
      .replace(HTML_COMMENT_PATTERN, '')
  );

  const cleaned = withoutDemos
    .replace(ANCHOR_PATTERN, anchorToMarkdownLink)
    .replace(STRONG_TAG_PATTERN, '**$2**')
    .replace(LINE_BREAK_PATTERN, ' ')
    .replace(TABLE_PATTERN, (table) => htmlTableToMarkdown(table, restore))
    .replace(IMAGE_PATTERN, '')
    .replace(EXPRESSION_LINE_PATTERN, '')
    .replace(TAG_PATTERN, '')
    .replace(/^[ \t]+$/gm, '')
    .replace(/\n{3,}/g, '\n\n')
    .trim();

  return restore(
    removeEmptyHeadings(cleaned)
      .replace(/\n{3,}/g, '\n\n')
      .trim()
  );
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
