import { readFileSync } from 'node:fs';
import { join } from 'node:path';

import {
  buildSections,
  dedupeTitles,
  pickDescription,
  renderLinkLine,
  renderLlmsTxt,
  truncateDescription,
} from './render';
import { ComponentsManifest, DocsManifest, StoryIndex } from './types';

function readFixture<T>(relativePath: string): T {
  return JSON.parse(readFileSync(join(__dirname, '__fixtures__', relativePath), 'utf8'));
}

const components = readFixture<ComponentsManifest>('manifests/components.json');
const docs = readFixture<DocsManifest>('manifests/docs.json');
const index = readFixture<StoryIndex>('index.json');

describe('truncateDescription', () => {
  it('returns short text unchanged', () => {
    expect(truncateDescription('A short note.')).toBe('A short note.');
  });

  it('collapses whitespace and newlines into one line', () => {
    expect(truncateDescription('First line.\n\n  Second   line.')).toBe('First line. Second line.');
  });

  it('cuts long text to 150 characters including the ellipsis', () => {
    const result = truncateDescription('word '.repeat(60));

    expect(result).toHaveLength(150);
    expect(result.endsWith('...')).toBe(true);
  });

  it('does not leave an open code span', () => {
    const text = `${'a'.repeat(140)} \`some code that runs past the limit\``;

    const result = truncateDescription(text);

    expect(result.split('`').length - 1).toBe(0);
    expect(result.endsWith('...')).toBe(true);
  });

  it('does not leave an open link', () => {
    const text = `${'a'.repeat(140)} [link text](https://example.com/a/very/long/path)`;

    const result = truncateDescription(text);

    expect(result).not.toContain('[');
    expect(result.endsWith('...')).toBe(true);
  });

  it('keeps a code span that closes before the limit', () => {
    const text = `Use \`Button\` for actions. ${'b'.repeat(200)}`;

    expect(truncateDescription(text).startsWith('Use `Button` for actions.')).toBe(true);
  });
});

describe('renderLinkLine', () => {
  it('renders a link with a description', () => {
    expect(renderLinkLine({ title: 'Button', url: 'llms/button.md', description: 'Triggers an action.' })).toBe(
      '- [Button](llms/button.md): Triggers an action.'
    );
  });

  it('omits the colon when there is no description', () => {
    expect(renderLinkLine({ title: 'Button', url: 'llms/button.md', description: '' })).toBe(
      '- [Button](llms/button.md)'
    );
  });
});

describe('dedupeTitles', () => {
  it('leaves unique titles alone', () => {
    expect(dedupeTitles(['Button', 'Text'])).toEqual(['Button', 'Text']);
  });

  it('numbers repeated titles from the second use', () => {
    expect(dedupeTitles(['Button', 'Text', 'Button', 'Button'])).toEqual([
      'Button',
      'Text',
      'Button (2)',
      'Button (3)',
    ]);
  });
});

describe('pickDescription', () => {
  it('uses the manifest description', () => {
    expect(pickDescription({ description: 'Applies typography styles.' })).toBe('Applies typography styles.');
  });

  it('falls back to the docgen description when the manifest has none', () => {
    expect(pickDescription({ reactDocgenTypescript: { description: 'From docgen.' } })).toBe('From docgen.');
  });

  it('skips a description that is only a link to the hosted docs', () => {
    expect(
      pickDescription({
        description: 'https://developers.grafana.com/ui/latest/index.html?path=/docs/inputs-button--docs',
        reactDocgenTypescript: { description: 'https://developers.grafana.com/ui/latest/index.html' },
      })
    ).toBe('');
  });

  it('prefers a real docgen description over a link-only manifest description', () => {
    expect(
      pickDescription({
        description: 'https://developers.grafana.com/ui/latest/index.html',
        reactDocgenTypescript: { description: 'A real sentence.' },
      })
    ).toBe('A real sentence.');
  });

  it('keeps only the first paragraph', () => {
    expect(pickDescription({ description: 'First paragraph.\n\nSecond paragraph.' })).toBe('First paragraph.');
  });

  it('returns an empty string when nothing is described', () => {
    expect(pickDescription({})).toBe('');
  });
});

describe('buildSections', () => {
  it('puts guides first, then one section per story group in alphabetical order', () => {
    const sections = buildSections({ components, docs, index });

    expect(sections.map((section) => section.heading)).toEqual([
      'Guides',
      'Alerting',
      'Foundations',
      'Inputs',
      'Utilities',
    ]);
  });

  it('titles guides with their sidebar path and sorts them', () => {
    const [guides] = buildSections({ components, docs, index });

    expect(guides.links.map((link) => link.title)).toEqual(['Alerting: Intro', 'Docs Overview: Intro']);
    expect(guides.links[1].url).toBe('llms/docs-overview-intro--docs.md');
  });

  it('links each component to its own page with a cleaned description', () => {
    const sections = buildSections({ components, docs, index });
    const foundations = sections.find((section) => section.heading === 'Foundations');

    expect(foundations?.links).toHaveLength(1);
    expect(foundations?.links[0].title).toBe('Text');
    expect(foundations?.links[0].url).toBe('llms/foundations-text.md');
    expect(foundations?.links[0].description.startsWith('The Text component can be used')).toBe(true);
  });

  it('leaves the description empty when the manifest only has a link to the hosted docs', () => {
    const sections = buildSections({ components, docs, index });
    const inputs = sections.find((section) => section.heading === 'Inputs');

    expect(inputs?.links[0].title).toBe('Button');
    expect(inputs?.links[0].description).toBe('');
  });

  it('keeps components that docgen could not read', () => {
    const sections = buildSections({ components, docs, index });
    const utilities = sections.find((section) => section.heading === 'Utilities');

    expect(utilities?.links.map((link) => link.url)).toEqual(['llms/utilities-usesplitter.md']);
  });

  it('prefixes links with the base URL and adds the missing slash', () => {
    const sections = buildSections({ components, docs, index, baseUrl: 'https://example.test/storybook/canary' });
    const inputs = sections.find((section) => section.heading === 'Inputs');

    expect(inputs?.links[0].url).toBe('https://example.test/storybook/canary/llms/inputs-button.md');
  });

  it('files a component under Components when the index does not know its stories', () => {
    const sections = buildSections({ components, docs, index: { entries: {} } });

    expect(sections.map((section) => section.heading)).toEqual(['Guides', 'Components']);
    expect(sections[1].links).toHaveLength(4);
  });
});

describe('renderLlmsTxt', () => {
  it('writes the title, summary and file lists in the order the spec requires', () => {
    const result = renderLlmsTxt({
      title: 'Grafana UI',
      summary: 'React components for Grafana.',
      sections: [
        { heading: 'Guides', links: [{ title: 'Intro', url: 'llms/intro.md', description: 'Start here.' }] },
        { heading: 'Inputs', links: [{ title: 'Button', url: 'llms/button.md', description: '' }] },
      ],
    });

    expect(result).toBe(
      [
        '# Grafana UI',
        '',
        '> React components for Grafana.',
        '',
        '## Guides',
        '',
        '- [Intro](llms/intro.md): Start here.',
        '',
        '## Inputs',
        '',
        '- [Button](llms/button.md)',
        '',
      ].join('\n')
    );
  });

  it('skips sections that have no links', () => {
    const result = renderLlmsTxt({
      title: 'Grafana UI',
      summary: 'Summary.',
      sections: [{ heading: 'Empty', links: [] }],
    });

    expect(result).not.toContain('## Empty');
  });

  it('numbers repeated titles inside one section', () => {
    const result = renderLlmsTxt({
      title: 'Grafana UI',
      summary: 'Summary.',
      sections: [
        {
          heading: 'Inputs',
          links: [
            { title: 'Select', url: 'llms/a.md', description: '' },
            { title: 'Select', url: 'llms/b.md', description: '' },
          ],
        },
      ],
    });

    expect(result).toContain('- [Select](llms/a.md)');
    expect(result).toContain('- [Select (2)](llms/b.md)');
  });
});
