import { rewriteStorybookLinks } from './links';

const pageIds = new Set(['inputs-button', 'inputs-iconbutton', 'forms-input', 'docs-overview-accessibility--docs']);

function rewrite(markdown: string): string {
  return rewriteStorybookLinks(markdown, pageIds, (pageId) => `${pageId}.md`);
}

describe('rewriteStorybookLinks', () => {
  it('points a query-style docs link at the generated page', () => {
    expect(rewrite('Use [IconButton](?path=/docs/inputs-iconbutton--docs) here.')).toBe(
      'Use [IconButton](inputs-iconbutton.md) here.'
    );
  });

  it('points a root-style docs link at the generated page', () => {
    expect(rewrite('See [Button](/docs/inputs-button--docs).')).toBe('See [Button](inputs-button.md).');
  });

  it('points a link to one story at the page of its component', () => {
    expect(rewrite('See [Input](/docs/forms-input--simple) and [Button](?path=/story/inputs-button--primary).')).toBe(
      'See [Input](forms-input.md) and [Button](inputs-button.md).'
    );
  });

  it('drops the anchor, which has no matching heading on the generated page', () => {
    expect(rewrite('[LinkButton](?path=/docs/inputs-button--docs#links)')).toBe('[LinkButton](inputs-button.md)');
  });

  it('finds a guide page, whose id keeps the --docs part', () => {
    expect(rewrite('[Accessibility](?path=/docs/docs-overview-accessibility--docs)')).toBe(
      '[Accessibility](docs-overview-accessibility--docs.md)'
    );
  });

  it('keeps only the link text when there is no generated page for the target', () => {
    expect(rewrite('Use the [Stack](/docs/layout-stack--docs) component instead.')).toBe(
      'Use the Stack component instead.'
    );
  });

  it('keeps inline code in the link text', () => {
    expect(rewrite('[`Button` page](?path=/docs/inputs-button--docs)')).toBe('[`Button` page](inputs-button.md)');
  });

  it('uses the link builder it is given', () => {
    const result = rewriteStorybookLinks(
      '[Button](/docs/inputs-button--docs)',
      pageIds,
      (pageId) => `https://example.test/llms/${pageId}.md`
    );

    expect(result).toBe('[Button](https://example.test/llms/inputs-button.md)');
  });

  it('leaves absolute links, anchors and other links alone', () => {
    const markdown = [
      '[hosted](https://developers.grafana.com/ui/latest/index.html?path=/docs/inputs-button--docs)',
      '[section](#props)',
      '[guide](https://example.test/guide.md)',
      '[local](./other.md)',
    ].join('\n');

    expect(rewrite(markdown)).toBe(markdown);
  });

  it('leaves code alone', () => {
    const markdown = [
      '```md',
      '[Button](/docs/inputs-button--docs)',
      '```',
      '',
      'Write `[Button](/docs/inputs-button--docs)`.',
    ].join('\n');

    expect(rewrite(markdown)).toBe(markdown);
  });
});
