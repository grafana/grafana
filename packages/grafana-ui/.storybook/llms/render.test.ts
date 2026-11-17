import { dedupeTitles, pickDescription, renderLinkLine, truncateDescription } from './render';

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
