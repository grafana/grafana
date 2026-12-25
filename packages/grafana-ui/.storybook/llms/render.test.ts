import { readFileSync } from 'node:fs';
import { join } from 'node:path';

import {
  buildSections,
  dedupeTitles,
  demoteHeadings,
  getDeprecation,
  pickDescription,
  renderComponentPage,
  renderGuidePage,
  renderLinkLine,
  renderLlmsFullTxt,
  renderLlmsTxt,
  truncateDescription,
} from './render';
import { ComponentManifestEntry, ComponentsManifest, DocsManifest, StoryIndex } from './types';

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

  it('describes a guide with the first paragraph of its cleaned content', () => {
    const [guides] = buildSections({ components, docs, index });

    expect(guides.links[0].description).toBe(
      'This is the alerting package for Grafana. It provides components and utilities for creating and managing alerts within Grafana.'
    );
  });

  it('describes a component with the first paragraph of its guidance when the manifest has no description', () => {
    const guidance = new Map([
      ['inputs-button', '# Button\n\nClickable elements that trigger actions.\n\n## Emphasis'],
    ]);

    const sections = buildSections({ components, docs, index, guidance });
    const inputs = sections.find((section) => section.heading === 'Inputs');

    expect(inputs?.links[0].description).toBe('Clickable elements that trigger actions.');
  });

  it('prefers the manifest description over the guidance', () => {
    const guidance = new Map([['foundations-text', '# Text\n\nSomething else entirely.']]);

    const sections = buildSections({ components, docs, index, guidance });
    const foundations = sections.find((section) => section.heading === 'Foundations');

    expect(foundations?.links[0].description.startsWith('The Text component can be used')).toBe(true);
  });

  it('starts the description of a deprecated component with the deprecation note', () => {
    const deprecatedComponents: ComponentsManifest = structuredClone(components);
    deprecatedComponents.components['foundations-text'].reactDocgenTypescript = {
      ...deprecatedComponents.components['foundations-text'].reactDocgenTypescript,
      tags: { deprecated: 'use Box instead\n\nhttps://developers.grafana.com/ui/latest/index.html?path=/docs/x--docs' },
    };

    const sections = buildSections({ components: deprecatedComponents, docs, index });
    const foundations = sections.find((section) => section.heading === 'Foundations');

    expect(foundations?.links[0].title).toBe('Text');
    expect(foundations?.links[0].description.startsWith('Deprecated: use Box instead. The Text component')).toBe(true);
  });

  it('writes only the Deprecated marker for a deprecated component with no note and no description', () => {
    const deprecatedComponents: ComponentsManifest = structuredClone(components);
    deprecatedComponents.components['utilities-usesplitter'].reactDocgenTypescript = { tags: { deprecated: '' } };

    const sections = buildSections({ components: deprecatedComponents, docs, index });
    const utilities = sections.find((section) => section.heading === 'Utilities');

    expect(utilities?.links[0].description).toBe('Deprecated.');
  });

  it('records the page id of every link so pages can be written in the same order', () => {
    const sections = buildSections({ components, docs, index });

    expect(sections[0].links.map((link) => link.pageId)).toEqual(['alerting-intro--docs', 'docs-overview-intro--docs']);
    expect(sections.flatMap((section) => section.links).every((link) => Boolean(link.pageId))).toBe(true);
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

describe('renderComponentPage', () => {
  it('writes the name, description, import line and examples for a documented component', () => {
    const text = components.components['foundations-text'];

    const page = renderComponentPage(text);

    expect(page.startsWith('# Text\n\nThe Text component can be used')).toBe(true);
    expect(page).toContain(`## Import\n\n\`\`\`tsx\n${text.import}\n\`\`\``);
    expect(page).toContain('## Examples');
    expect(page).toContain(`### ${text.stories[0].name}\n\n\`\`\`tsx\n${text.stories[0].snippet}\n\`\`\``);
  });

  it('leaves out a description that is only a link to the hosted docs', () => {
    const page = renderComponentPage(components.components['inputs-button']);

    expect(page).not.toContain('https://developers.grafana.com');
  });

  it('lists props in a table with enum values, defaults and escaped pipes', () => {
    const page = renderComponentPage(components.components['inputs-button']);
    const sizeRow = page.split('\n').find((line) => line.startsWith('| `size`'));

    expect(page).toContain('## Props\n\n| Prop | Type | Required | Default | Description |');
    expect(sizeRow?.startsWith('| `size` | `"lg" \\| "md" \\| "sm" \\| "xs"` | no | `md` |')).toBe(true);
  });

  it('marks required props and flattens multi-line descriptions', () => {
    const entry: ComponentManifestEntry = {
      id: 'inputs-example',
      name: 'Example',
      path: './Example.story.tsx',
      stories: [],
      reactDocgenTypescript: {
        props: {
          label: {
            name: 'label',
            required: true,
            type: { name: 'string' },
            description: 'First line.\nSecond line | with a pipe.',
          },
        },
      },
    };

    const page = renderComponentPage(entry);

    expect(page).toContain('| `label` | `string` | yes |  | First line. Second line \\| with a pipe. |');
  });

  it('shows the first twelve values of a long enum and counts the rest', () => {
    const iconNames = Array.from({ length: 15 }, (_, position) => `"icon-${position + 1}"`);
    const entry: ComponentManifestEntry = {
      id: 'inputs-example',
      name: 'Example',
      path: './Example.story.tsx',
      stories: [],
      reactDocgenTypescript: {
        props: {
          icon: {
            name: 'icon',
            type: { name: 'enum', raw: 'IconName', value: iconNames.map((value) => ({ value })) },
          },
        },
      },
    };

    const page = renderComponentPage(entry);

    expect(page).toContain(`${iconNames.slice(0, 12).join(' \\| ')} \\| ... (3 more)`);
    expect(page).not.toContain('"icon-13"');
  });

  it('shows a short enum in full', () => {
    const page = renderComponentPage(components.components['inputs-button']);

    expect(page).toContain('`"lg" \\| "md" \\| "sm" \\| "xs"`');
    expect(page).not.toContain('more)');
  });

  it('replaces absolute import paths in prop types with the package name', () => {
    const monacoType =
      '((monaco: typeof import("/Users/someone/work/node_modules/.pnpm/monaco-editor@0.34.1/node_modules/monaco-editor/esm/vs/editor/editor.api")) => void)';
    const localType = '(value: import("/Users/someone/work/src/internal/types").Value) => void';
    const entry: ComponentManifestEntry = {
      id: 'inputs-editor',
      name: 'Editor',
      path: './Editor.story.tsx',
      stories: [],
      reactDocgenTypescript: {
        props: {
          onMount: { name: 'onMount', type: { name: monacoType } },
          onChange: { name: 'onChange', type: { name: localType } },
        },
      },
    };

    const page = renderComponentPage(entry);

    expect(page).toContain('typeof import("monaco-editor")');
    expect(page).toContain('import("...").Value');
    expect(page).not.toContain('/Users/');
  });

  it('skips the props table for a component docgen could not read, without leaking the error', () => {
    const page = renderComponentPage(components.components['utilities-usesplitter']);

    expect(page).toContain('## Examples');
    expect(page).not.toContain('## Props');
    expect(page).not.toContain('No component found');
    expect(page).not.toContain('/Users/');
  });

  it('adds a Guidance section after the description, without the guide title and with nested headings', () => {
    const text = components.components['foundations-text'];
    const guidance = '# Text\n\nUse Text for copy.\n\n## Do\n\n- Keep it short.\n\n### Detail\n\nMore.';

    const page = renderComponentPage(text, guidance);

    expect(page).toContain(
      '## Guidance\n\nUse Text for copy.\n\n### Do\n\n- Keep it short.\n\n#### Detail\n\nMore.\n\n## Import'
    );
    expect(page.split('\n').filter((line) => line === '# Text')).toHaveLength(1);
  });

  it('leaves out the Guidance section when there is no guidance or only a title', () => {
    const text = components.components['foundations-text'];

    expect(renderComponentPage(text)).not.toContain('## Guidance');
    expect(renderComponentPage(text, '# Text')).not.toContain('## Guidance');
  });

  it('puts a deprecation notice right under the title', () => {
    const text = components.components['foundations-text'];

    const withNote = renderComponentPage(text, undefined, { note: 'Use Box instead' });
    const withoutNote = renderComponentPage(text, undefined, { note: '' });

    expect(withNote.startsWith('# Text\n\n> **Deprecated:** Use Box instead.\n\nThe Text component')).toBe(true);
    expect(withoutNote.startsWith('# Text\n\n> **Deprecated.**\n\n')).toBe(true);
    expect(renderComponentPage(text)).not.toContain('Deprecated');
  });

  it('turns JSDoc links in prop descriptions into plain text', () => {
    const entry: ComponentManifestEntry = {
      id: 'inputs-combobox',
      name: 'Combobox',
      path: './Combobox.story.tsx',
      stories: [],
      reactDocgenTypescript: {
        props: {
          isOpen: {
            name: 'isOpen',
            type: { name: 'boolean' },
            description: 'Use with {@link onIsOpenChange} or see {@link https://example.test/docs the docs}.',
          },
        },
      },
    };

    const page = renderComponentPage(entry);

    expect(page).toContain('Use with onIsOpenChange or see the docs.');
    expect(page).not.toContain('{@link');
  });

  it('shows a deprecated prop as Deprecated instead of the raw tag', () => {
    const entry: ComponentManifestEntry = {
      id: 'overlays-drawer',
      name: 'Drawer',
      path: './Drawer.story.tsx',
      stories: [],
      reactDocgenTypescript: {
        props: {
          width: { name: 'width', type: { name: 'string' }, description: '@deprecated use the size property instead' },
          confirm: {
            name: 'confirm',
            type: { name: 'string' },
            description: 'Confirm variant\n@deprecated Use `confirmVariant` instead.',
          },
          inline: { name: 'inline', type: { name: 'boolean' }, description: '@deprecated' },
        },
      },
    };

    const page = renderComponentPage(entry);

    expect(page).toContain('| `width` | `string` | no |  | Deprecated: use the size property instead |');
    expect(page).toContain(
      '| `confirm` | `string` | no |  | Confirm variant Deprecated: Use `confirmVariant` instead. |'
    );
    expect(page).toContain('| `inline` | `boolean` | no |  | Deprecated. |');
    expect(page).not.toContain('@deprecated');
  });

  it('skips sections that have no content', () => {
    const page = renderComponentPage({ id: 'x', name: 'Bare', path: './Bare.story.tsx', stories: [] });

    expect(page).toBe('# Bare\n');
  });
});

describe('renderGuidePage', () => {
  it('uses the cleaned content when it already starts with a heading', () => {
    const page = renderGuidePage(docs.docs['docs-overview-intro--docs']);

    expect(page.startsWith('# Grafana React Components\n')).toBe(true);
    expect(page.endsWith('\n')).toBe(true);
  });

  it('adds a title from the sidebar path when the content has no heading', () => {
    const page = renderGuidePage({
      id: 'docs-overview-notes--docs',
      name: 'Docs',
      path: './Notes.mdx',
      title: 'Docs Overview/Notes',
      content: "import { Meta } from '@storybook/addon-docs/blocks';\n\nSome notes.",
    });

    expect(page).toBe('# Docs Overview: Notes\n\nSome notes.\n');
  });
});

describe('getDeprecation', () => {
  function componentWithDeprecatedTag(deprecated: string): ComponentManifestEntry {
    return {
      id: 'layout-groups',
      name: 'Groups',
      path: './Groups.story.tsx',
      stories: [{ id: 'layout-groups--basic', name: 'Basic', snippet: '' }],
      reactDocgenTypescript: { tags: { deprecated } },
    };
  }
  const plainIndex: StoryIndex = {
    entries: { 'layout-groups--basic': { id: 'layout-groups--basic', title: 'Layout/Groups', type: 'story' } },
  };

  it('returns nothing for a component that is not deprecated', () => {
    expect(getDeprecation(components.components['foundations-text'], index)).toBeUndefined();
  });

  it('uses the @deprecated tag as the note and drops the hosted docs link', () => {
    const component = componentWithDeprecatedTag(
      'use Stack component instead\n\nhttps://developers.grafana.com/ui/latest/index.html?path=/docs/layout-groups--docs'
    );

    expect(getDeprecation(component, plainIndex)).toEqual({ note: 'use Stack component instead' });
  });

  it('turns JSDoc link syntax into plain text and drops links to the hosted Storybook', () => {
    const component = componentWithDeprecatedTag(
      'Please use the {@link Field } component, {@link https://developers.grafana.com/ui/latest/index.html?path=/story/forms-field--simple See Storybook}.'
    );

    expect(getDeprecation(component, plainIndex)?.note).toBe('Please use the Field component.');
  });

  it('removes a hosted docs link that is glued to the end of the note', () => {
    const component = componentWithDeprecatedTag(
      'Use {@link SecretInput } instead, {@link https://developers.grafana.com/ui/latest/index.html?path=/story/a--b as seen in Storybook}https://developers.grafana.com/ui/latest/index.html?path=/docs/c--docs'
    );

    expect(getDeprecation(component, plainIndex)?.note).toBe('Use SecretInput instead');
  });

  it('keeps links to other sites', () => {
    const component = componentWithDeprecatedTag('Use X, see [the guide](https://github.com/grafana/x/guide.md).');

    expect(getDeprecation(component, plainIndex)?.note).toBe(
      'Use X, see [the guide](https://github.com/grafana/x/guide.md).'
    );
  });

  it('treats a tag with no note, or only a hosted docs link, as deprecated without a note', () => {
    expect(getDeprecation(componentWithDeprecatedTag(''), plainIndex)).toEqual({ note: '' });
    expect(
      getDeprecation(
        componentWithDeprecatedTag('https://developers.grafana.com/ui/latest/index.html?path=/docs/a--docs'),
        plainIndex
      )
    ).toEqual({ note: '' });
  });

  it('treats a component in a Deprecated story folder as deprecated even without a tag', () => {
    const component: ComponentManifestEntry = {
      id: 'inputs-deprecated-buttonselect',
      name: 'ButtonSelect',
      path: './ButtonSelect.story.tsx',
      stories: [{ id: 'inputs-deprecated-buttonselect--basic', name: 'Basic', snippet: '' }],
    };
    const folderIndex: StoryIndex = {
      entries: {
        'inputs-deprecated-buttonselect--basic': {
          id: 'inputs-deprecated-buttonselect--basic',
          title: 'Inputs/Deprecated/ButtonSelect',
          type: 'story',
        },
      },
    };

    expect(getDeprecation(component, folderIndex)).toEqual({ note: '' });
  });
});

describe('demoteHeadings', () => {
  it('moves every heading down one level', () => {
    expect(demoteHeadings('# A\n\ntext\n\n## B')).toBe('## A\n\ntext\n\n### B');
  });

  it('leaves headings inside code fences alone', () => {
    const markdown = '# A\n\n```sh\n# a comment\n```\n';

    expect(demoteHeadings(markdown)).toBe('## A\n\n```sh\n# a comment\n```\n');
  });

  it('stops at level six', () => {
    expect(demoteHeadings('###### Deep')).toBe('###### Deep');
  });

  it('ignores hash signs that are not headings', () => {
    expect(demoteHeadings('#hashtag')).toBe('#hashtag');
  });
});

describe('renderLlmsFullTxt', () => {
  it('writes the header, then each page with demoted headings, separated by rules', () => {
    const result = renderLlmsFullTxt({
      title: 'Grafana UI',
      summary: 'React components for Grafana.',
      pages: ['# Intro\n\nStart here.', '# Button\n\n## Props'],
    });

    expect(result).toBe(
      [
        '# Grafana UI',
        '',
        '> React components for Grafana.',
        '',
        '## Intro',
        '',
        'Start here.',
        '',
        '---',
        '',
        '## Button',
        '',
        '### Props',
        '',
      ].join('\n')
    );
  });
});
