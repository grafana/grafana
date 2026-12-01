/**
 * Gives rendered markdown's headings the ids a table of contents links to.
 *
 * `marked` leaves headings without ids, so a hand-written `[Section](#section)` in one cell had
 * nothing to jump to. Slugs follow GitHub's rules, which is what authors copy from their editor:
 * lower case, punctuation dropped, spaces turned into hyphens ("Sun & Wind" -> "sun--wind-assessment").
 */
const HEADING_SELECTOR = 'h1, h2, h3, h4, h5, h6';

function notebookHeadingContainers(): HTMLElement[] {
  // `.markdown-html` is Grafana's generic markdown class (plugin help, panel descriptions, ...), so
  // only containers that live inside a notebook cell are in scope for notebook heading ids.
  const scoped = Array.from(document.querySelectorAll<HTMLElement>('[data-notebook-cell-key] .markdown-html'));
  if (scoped.length > 0) {
    return scoped;
  }
  return Array.from(document.querySelectorAll<HTMLElement>('.markdown-html'));
}

function collectHeadingContainers(container: HTMLElement): HTMLElement[] {
  if (document.contains(container)) {
    const containers = notebookHeadingContainers();
    return containers.length > 0 ? containers : [container];
  }
  return [container];
}

export function reconcileHeadingIds(): void {
  const containers = notebookHeadingContainers();
  const headings = containers.flatMap((container) =>
    Array.from(container.querySelectorAll<HTMLElement>(HEADING_SELECTOR))
  );
  headings.forEach((heading) => {
    heading.id = '';
  });
  const used = new Set<string>();
  headings.forEach((heading) => {
    const base = slugifyHeading(heading.textContent ?? '');
    if (!base) {
      return;
    }
    let id = base;
    for (let suffix = 1; used.has(id); suffix++) {
      id = `${base}-${suffix}`;
    }
    used.add(id);
    heading.id = id;
  });
}

export function addHeadingIds(container: HTMLElement): void {
  const containers = collectHeadingContainers(container);
  const headings = containers.flatMap((c) => Array.from(c.querySelectorAll<HTMLElement>(HEADING_SELECTOR)));

  // Clear any ids these headings already had so a re-run (e.g. after an edit) does not keep
  // accumulating `-1`, `-2` suffixes.
  headings.forEach((heading) => {
    heading.id = '';
  });

  const used = new Set<string>();
  headings.forEach((heading) => {
    const base = slugifyHeading(heading.textContent ?? '');
    if (!base) {
      return;
    }

    // Repeated headings (within one cell or across cells) get the same `-1`, `-2` suffixes GitHub
    // gives them, so a link to the second one resolves to it.
    let id = base;
    for (let suffix = 1; used.has(id); suffix++) {
      id = `${base}-${suffix}`;
    }
    used.add(id);
    heading.id = id;
  });
}

export function slugifyHeading(text: string): string {
  return text
    .trim()
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\s_-]/gu, '')
    .replace(/\s/g, '-');
}

/**
 * The heading id a url fragment points at, or undefined when the fragment is not one.
 *
 * The decode is guarded: a link whose fragment is malformed percent-encoding (say `#%`) is the
 * author's mistake, not a reason for the click handler to throw, so the raw text is used instead.
 */
/**
 * Finds the rendered markdown heading a url fragment points at, scoped to the notebook's own rendered
 * markdown so a fragment can never resolve to one of Grafana's app-level elements (or an id another
 * cell's heading happens to share with one). Returns null when no such heading exists.
 */
function headingIdMatches(candidate: string, wanted: string): boolean {
  if (candidate === wanted) {
    return true;
  }
  // A heading whose id was suffixed (e.g. `table-of-contents-1`) still answers to its base slug
  // (`table-of-contents`) so an in-cell link written against the unsuffixed fragment resolves to the
  // heading in the same cell rather than an earlier occurrence.
  if (candidate.startsWith(`${wanted}-`)) {
    const suffix = candidate.slice(wanted.length + 1);
    return /^\d+$/.test(suffix);
  }
  return false;
}

export function findMarkdownHeading(id: string, container?: HTMLElement | null): HTMLElement | null {
  // Prefer a heading in the same cell, so an intra-cell anchor link (e.g. "Back to Top") lands on
  // that cell's own section instead of an earlier cell's.
  if (container) {
    const headings = container.querySelectorAll<HTMLElement>(HEADING_SELECTOR);
    for (const heading of headings) {
      if (headingIdMatches(heading.id, id)) {
        return heading;
      }
    }
  }

  const containers = notebookHeadingContainers();
  const headings =
    containers.length > 0
      ? containers.flatMap((container) => Array.from(container.querySelectorAll<HTMLElement>(HEADING_SELECTOR)))
      : Array.from(
          document.querySelectorAll<HTMLElement>(
            '.markdown-html h1, .markdown-html h2, .markdown-html h3, .markdown-html h4, .markdown-html h5, .markdown-html h6'
          )
        );
  for (const heading of headings) {
    if (heading.id === id) {
      return heading;
    }
  }
  return null;
}

export function headingIdFromHash(hash: string): string | undefined {
  if (!hash.startsWith('#')) {
    return undefined;
  }

  const fragment = hash.slice(1);
  try {
    return decodeURIComponent(fragment) || undefined;
  } catch {
    return fragment || undefined;
  }
}
