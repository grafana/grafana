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
