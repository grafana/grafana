import {
  addHeadingIds,
  findMarkdownHeading,
  HEADING_ID_PREFIX,
  headingIdFromHash,
  slugifyHeading,
} from './markdownHeadingAnchors';

function idsIn(html: string): string[] {
  const container = document.createElement('div');
  container.innerHTML = html;
  addHeadingIds(container);
  return Array.from(container.querySelectorAll('h1, h2, h3, h4, h5, h6')).map((heading) => heading.id);
}

describe('slugifyHeading', () => {
  it.each([
    ['Table of Contents', 'table-of-contents'],
    ['Sun & Wind Assessment', 'sun--wind-assessment'],
    ['Choosing the Right Containers', 'choosing-the-right-containers'],
    ['Top Starter Plants', 'top-starter-plants'],
    ['C# notes', 'c-notes'],
  ])('turns %j into %j the way GitHub does', (text, slug) => {
    expect(slugifyHeading(text)).toBe(slug);
  });
});

describe('addHeadingIds', () => {
  it('gives every heading its prefixed slug as an id', () => {
    const html = '<h1>Container Gardening</h1><p>intro</p><h2>Table of Contents</h2><h3>Herbs</h3>';

    expect(idsIn(html)).toEqual([
      `${HEADING_ID_PREFIX}container-gardening`,
      `${HEADING_ID_PREFIX}table-of-contents`,
      `${HEADING_ID_PREFIX}herbs`,
    ]);
  });

  it('reads the heading text, not its markup, when building the slug', () => {
    const html = '<h2><strong>Bold</strong> title</h2>';

    expect(idsIn(html)).toEqual([`${HEADING_ID_PREFIX}bold-title`]);
  });

  it('suffixes repeated headings so the second one is still linkable', () => {
    const html = '<h2>Notes</h2><h2>Notes</h2>';

    expect(idsIn(html)).toEqual([`${HEADING_ID_PREFIX}notes`, `${HEADING_ID_PREFIX}notes-1`]);
  });

  it('leaves a heading that has no letters or digits alone', () => {
    const html = '<h2>!!!</h2>';

    expect(idsIn(html)).toEqual(['']);
  });
});

describe('findMarkdownHeading', () => {
  afterEach(() => {
    document.body.innerHTML = '';
  });

  it('resolves an unprefixed fragment id to the prefixed heading inside notebook cells', () => {
    const appElement = document.createElement('div');
    appElement.id = 'herbs';
    document.body.appendChild(appElement);

    const cell = document.createElement('div');
    cell.setAttribute('data-notebook-cell-key', 'cell-1');
    const markdown = document.createElement('div');
    markdown.className = 'markdown-html';
    markdown.innerHTML = '<h2>Herbs</h2>';
    cell.appendChild(markdown);
    document.body.appendChild(cell);

    addHeadingIds(markdown);

    const found = findMarkdownHeading('herbs');
    expect(found).toBe(markdown.querySelector('h2'));
    expect(found?.id).toBe(`${HEADING_ID_PREFIX}herbs`);
  });
});

describe('headingIdFromHash', () => {
  it('decodes a percent-encoded fragment', () => {
    expect(headingIdFromHash('#caf%C3%A9')).toBe('café');
  });

  it('falls back to the raw fragment instead of throwing on malformed encoding', () => {
    expect(headingIdFromHash('#%')).toBe('%');
  });

  it('ignores anything that is not a fragment', () => {
    expect(headingIdFromHash('https://grafana.com#herbs')).toBeUndefined();
    expect(headingIdFromHash('#')).toBeUndefined();
  });
});
