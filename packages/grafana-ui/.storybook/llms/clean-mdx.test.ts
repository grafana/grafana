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
      '',
      'Text.',
    ].join('\n');

    expect(cleanMdx(mdx)).toBe('# Title\n\nText.');
  });

  it('removes the Meta tag, including one that spans lines', () => {
    const mdx =
      '<Meta\n  title="Docs/Intro"\n  parameters={{ options: { isToolshown: false } }}\n/>\n\n# Title\n\nText.';

    expect(cleanMdx(mdx)).toBe('# Title\n\nText.');
  });

  it('turns anchor tags into markdown links whatever the attribute order', () => {
    const mdx =
      'Read the <a target="_blank" href="https://example.test/guide" rel="noopener noreferrer">style guide</a> and <a href="https://example.test/two">the second</a>.';

    expect(cleanMdx(mdx)).toBe(
      'Read the [style guide](https://example.test/guide) and [the second](https://example.test/two).'
    );
  });

  it('strips other tags and keeps their text', () => {
    expect(cleanMdx('Use <span>plain</span> words and <Callout>a note</Callout>.')).toBe('Use plain words and a note.');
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

  it('drops self-closing demo components', () => {
    expect(cleanMdx('Intro.\n\n<Canvas of={ButtonStories.Basic} />\n\n<ArgTypes of={Button} />\n\nOutro.')).toBe(
      'Intro.\n\nOutro.'
    );
  });

  it('drops demo blocks with children, even when attributes contain a greater-than sign', () => {
    const mdx = [
      'Before.',
      '',
      '<Button variant="primary" onClick={() => doSomething()} style={{ margin: 5 }}>',
      "  {'Small'}",
      '</Button>',
      '',
      'After.',
    ].join('\n');

    expect(cleanMdx(mdx)).toBe('Before.\n\nAfter.');
  });

  it('drops a demo block that contains another component with the same name', () => {
    const mdx = 'Before.\n\n<Stack2>\n<Stack2>inner</Stack2>\n</Stack2>\n\nAfter.';

    expect(cleanMdx(mdx)).toBe('Before.\n\nAfter.');
  });

  it('keeps the prose inside layout wrappers and drops the demos inside them', () => {
    const mdx = [
      '<Stack direction="row" gap={4}>',
      '  <div>',
      '',
      '#### Icon Button',
      '',
      '**Note:** use IconButton instead.',
      '',
      '  </div>',
      '  <Button size="sm">',
      "    {'Small'}",
      '  </Button>',
      '</Stack>',
    ].join('\n');

    expect(cleanMdx(mdx)).toBe('#### Icon Button\n\n**Note:** use IconButton instead.');
  });

  it('turns an HTML table into a markdown table', () => {
    const mdx = [
      '<table>',
      '  <thead>',
      '    <tr>',
      '      <th scope="col">Size</th>',
      '      <th scope="col">Font</th>',
      '    </tr>',
      '  </thead>',
      '  <tbody>',
      '    <tr>',
      '      <th scope="row">Small</th>',
      '      <td>',
      '        <p>12px or <code>sm | xs</code></p>',
      '      </td>',
      '    </tr>',
      '  </tbody>',
      '</table>',
    ].join('\n');

    expect(cleanMdx(mdx)).toBe(['| Size | Font |', '| --- | --- |', '| Small | 12px or `sm \\| xs` |'].join('\n'));
  });

  it('separates the paragraphs of one table cell with semicolons', () => {
    const mdx = [
      '<table>',
      '  <tr><th>Type</th><th>Examples</th></tr>',
      '  <tr>',
      '    <td>Primary</td>',
      '    <td>',
      '      <p>Filled with Label</p>',
      '      <p>Filled with Icon + Label</p>',
      '    </td>',
      '  </tr>',
      '</table>',
    ].join('\n');

    expect(cleanMdx(mdx)).toContain('| Primary | Filled with Label; Filled with Icon + Label |');
  });

  it('drops images, whose files are not part of the output', () => {
    expect(cleanMdx("Text.\n\n![button sizes](./images/button.sizes.png 'Visual representation')\n\nMore.")).toBe(
      'Text.\n\nMore.'
    );
  });

  it('drops lines that only hold a JSX expression', () => {
    expect(cleanMdx("Text.\n\n{' '}\n\nMore.")).toBe('Text.\n\nMore.');
  });

  it('turns code, strong and line break tags into markdown', () => {
    expect(cleanMdx('Use <code>fill</code> and <strong>never</strong> mix.<br />Next line.')).toBe(
      'Use `fill` and **never** mix. Next line.'
    );
  });

  it('keeps the text after an unclosed component tag', () => {
    expect(cleanMdx('<Widget>\nsome text')).toBe('some text');
  });

  it('removes a heading that has nothing under it before the next heading of the same level', () => {
    expect(cleanMdx('## Empty\n\n## Full\n\nText.')).toBe('## Full\n\nText.');
  });

  it('removes empty headings at the end, such as the ones left behind by a dropped props table', () => {
    expect(cleanMdx('Text.\n\n### Accessibility\n\n### Props\n\n<ArgTypes of={Button} />')).toBe('Text.');
  });

  it('removes a heading that is followed by a higher level heading', () => {
    expect(cleanMdx('### Props\n\n## Next\n\nText.')).toBe('## Next\n\nText.');
  });

  it('removes a parent heading that is left empty once its only sub-heading is removed', () => {
    expect(cleanMdx('Intro.\n\n## Parent\n\n### Child')).toBe('Intro.');
  });

  it('keeps a heading that only introduces sub-headings', () => {
    const mdx = '## Usage\n\n### Detail\n\nText.';

    expect(cleanMdx(mdx)).toBe(mdx);
  });

  it('keeps a heading that has a line of text, even a placeholder', () => {
    const mdx = "### Do's and don'ts\n\nNo component-specific guidance documented yet.";

    expect(cleanMdx(mdx)).toBe(mdx);
  });

  it('keeps a heading whose content is a code block, and ignores hash lines inside code', () => {
    const mdx = '## Install\n\n```sh\n# a comment\nnpm install\n```';

    expect(cleanMdx(mdx)).toBe(mdx);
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
