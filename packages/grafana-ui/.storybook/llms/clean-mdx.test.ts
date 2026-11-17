import { readFileSync } from 'node:fs';
import { join } from 'node:path';

import { cleanMdx, firstParagraph } from './clean-mdx';
import { DocsManifest } from './types';

describe('cleanMdx', () => {
  it('removes single-line and multi-line imports', () => {
    const mdx = [
      "import { Meta } from '@storybook/addon-docs/blocks';",
      'import {',
      '  Canvas,',
      '  Controls,',
      "} from '@storybook/addon-docs/blocks';",
      '',
      '# Title',
    ].join('\n');

    expect(cleanMdx(mdx)).toBe('# Title');
  });

  it('removes the Meta tag, including one that spans lines', () => {
    const mdx = '<Meta\n  title="Docs/Intro"\n  parameters={{ options: { isToolshown: false } }}\n/>\n\n# Title';

    expect(cleanMdx(mdx)).toBe('# Title');
  });

  it('turns anchor tags into markdown links whatever the attribute order', () => {
    const mdx =
      'Read the <a target="_blank" href="https://example.test/guide" rel="noopener noreferrer">style guide</a> and <a href="https://example.test/two">the second</a>.';

    expect(cleanMdx(mdx)).toBe(
      'Read the [style guide](https://example.test/guide) and [the second](https://example.test/two).'
    );
  });

  it('strips other tags and keeps their text', () => {
    expect(cleanMdx('Use <b>bold</b> words and <Callout>a note</Callout>.')).toBe('Use bold words and a note.');
  });

  it('removes comments', () => {
    expect(cleanMdx('Before\n\n{/* an mdx comment */}\n\n<!-- an html comment -->\n\nAfter')).toBe('Before\n\nAfter');
  });

  it('leaves code fences untouched, including imports and tags inside them', () => {
    const mdx = ['```tsx', "import { Field } from '@grafana/ui';", '<Field label="Name"><Input /></Field>', '```'].join(
      '\n'
    );

    expect(cleanMdx(mdx)).toBe(mdx);
  });

  it('leaves inline code untouched', () => {
    expect(cleanMdx('Wrap inputs in `<Field>` and `<a href="x">`.')).toBe(
      'Wrap inputs in `<Field>` and `<a href="x">`.'
    );
  });

  it('collapses runs of blank lines and trims the ends', () => {
    expect(cleanMdx('\n\n# Title\n\n\n\n\nText\n\n')).toBe('# Title\n\nText');
  });

  it('cleans the real docs pages', () => {
    const docs: DocsManifest = JSON.parse(
      readFileSync(join(__dirname, '__fixtures__', 'manifests', 'docs.json'), 'utf8')
    );

    const cleaned = cleanMdx(docs.docs['docs-overview-intro--docs'].content);

    expect(cleaned.startsWith('# Grafana React Components')).toBe(true);
    expect(cleaned).not.toContain('<Meta');
    expect(cleaned).not.toContain('import { Meta }');
    expect(cleaned).toContain('[Grafana](https://github.com/grafana/grafana)');
  });
});

describe('firstParagraph', () => {
  it('returns the first prose paragraph after the heading', () => {
    expect(firstParagraph('# Title\n\nFirst paragraph\nsecond line.\n\nSecond paragraph.')).toBe(
      'First paragraph second line.'
    );
  });

  it('skips code fences, tables and sub headings', () => {
    const markdown = [
      '# Title',
      '',
      '```bash',
      'npm install',
      '```',
      '',
      '## Setup',
      '',
      '| a | b |',
      '',
      'Real text.',
    ].join('\n');

    expect(firstParagraph(markdown)).toBe('Real text.');
  });

  it('returns an empty string when there is no prose', () => {
    expect(firstParagraph('# Title\n\n## Another')).toBe('');
  });
});
