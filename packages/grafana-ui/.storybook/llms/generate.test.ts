import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';

import { generateLlmsFiles } from './generate';

let buildDir: string;

function readBuildFile(relativePath: string): string {
  return readFileSync(join(buildDir, relativePath), 'utf8');
}

beforeEach(() => {
  buildDir = mkdtempSync(join(tmpdir(), 'llms-test-'));
  cpSync(join(__dirname, '__fixtures__'), buildDir, { recursive: true });
});

afterEach(() => {
  rmSync(buildDir, { recursive: true, force: true });
});

describe('generateLlmsFiles', () => {
  it('writes llms.txt with the title, summary and link sections', async () => {
    await generateLlmsFiles({ buildDir });

    const llmsTxt = readBuildFile('llms.txt');

    expect(llmsTxt.startsWith('# Grafana UI\n\n> ')).toBe(true);
    expect(llmsTxt).toContain('\n## Guides\n');
    expect(llmsTxt).toContain('\n## Inputs\n');
    expect(llmsTxt).toContain('- [Text](llms/foundations-text.md): The Text component can be used');
  });

  it('writes a page for every link in llms.txt', async () => {
    await generateLlmsFiles({ buildDir });

    const linkedPaths = [...readBuildFile('llms.txt').matchAll(/\]\((llms\/[^)]+)\)/g)].map((match) => match[1]);

    expect(linkedPaths).toHaveLength(6);
    for (const linkedPath of linkedPaths) {
      expect(existsSync(join(buildDir, linkedPath))).toBe(true);
    }
  });

  it('writes component and guide pages', async () => {
    await generateLlmsFiles({ buildDir });

    expect(readBuildFile('llms/foundations-text.md').startsWith('# Text\n')).toBe(true);
    expect(readBuildFile('llms/docs-overview-intro--docs.md').startsWith('# Grafana React Components\n')).toBe(true);
  });

  it('writes llms-full.txt with guides first, then components, separated by rules', async () => {
    await generateLlmsFiles({ buildDir });

    const full = readBuildFile('llms-full.txt');
    const order = [
      '## @grafana/alerting',
      '## Grafana React Components',
      '## StateIcon',
      '## Text',
      '## Button',
      '## useSplitter',
    ].map((heading) => full.indexOf(`\n${heading}\n`));

    expect(order.every((position) => position > -1)).toBe(true);
    expect(order).toEqual([...order].sort((a, b) => a - b));
    expect(full).toContain('\n\n---\n\n');
  });

  it('reports how many pages it wrote', async () => {
    await expect(generateLlmsFiles({ buildDir })).resolves.toEqual({
      componentPages: 4,
      guidePages: 2,
      guidancePages: 0,
    });
  });

  it('marks a deprecated component in llms.txt, on its page and in llms-full.txt', async () => {
    const manifestPath = join(buildDir, 'manifests', 'components.json');
    const manifest = JSON.parse(readFileSync(manifestPath, 'utf8'));
    manifest.components['foundations-text'].reactDocgenTypescript.tags = {
      deprecated: 'use Box instead\n\nhttps://developers.grafana.com/ui/latest/index.html?path=/docs/x--docs',
    };
    writeFileSync(manifestPath, JSON.stringify(manifest));

    await generateLlmsFiles({ buildDir });

    expect(readBuildFile('llms.txt')).toContain(
      '- [Text](llms/foundations-text.md): Deprecated: use Box instead. The Text component'
    );
    expect(readBuildFile('llms/foundations-text.md')).toContain('# Text\n\n> **Deprecated:** use Box instead.\n\n');
    expect(readBuildFile('llms-full.txt')).toContain('## Text\n\n> **Deprecated:** use Box instead.\n\n');
    expect(readBuildFile('llms/inputs-button.md')).not.toContain('Deprecated');
  });

  it('uses the base URL for links', async () => {
    await generateLlmsFiles({ buildDir, baseUrl: 'https://example.test/storybook/canary/' });

    expect(readBuildFile('llms.txt')).toContain(
      '- [Text](https://example.test/storybook/canary/llms/foundations-text.md)'
    );
    expect(existsSync(join(buildDir, 'llms', 'foundations-text.md'))).toBe(true);
  });

  it('fails and writes nothing when the manifests are missing', async () => {
    rmSync(join(buildDir, 'manifests'), { recursive: true });

    await expect(generateLlmsFiles({ buildDir })).rejects.toThrow(/components\.json/);
    expect(existsSync(join(buildDir, 'llms.txt'))).toBe(false);
  });

  it('fails when a manifest does not have the expected shape', async () => {
    writeFileSync(join(buildDir, 'manifests', 'components.json'), '{"v":1}');

    await expect(generateLlmsFiles({ buildDir })).rejects.toThrow(/components\.json.*"components"/);
  });

  it('fails on a page id that could write outside the output folder', async () => {
    const manifestPath = join(buildDir, 'manifests', 'components.json');
    const manifest = JSON.parse(readFileSync(manifestPath, 'utf8'));
    manifest.components['foundations-text'].id = '../evil';
    writeFileSync(manifestPath, JSON.stringify(manifest));

    await expect(generateLlmsFiles({ buildDir })).rejects.toThrow(/unsafe page id/i);
    expect(existsSync(join(buildDir, 'llms.txt'))).toBe(false);
  });
});

describe('generateLlmsFiles with a package folder', () => {
  let packageDir: string;

  function writePackageFile(relativePath: string, content: string): void {
    const fullPath = join(packageDir, relativePath);
    mkdirSync(dirname(fullPath), { recursive: true });
    writeFileSync(fullPath, content);
  }

  beforeEach(() => {
    packageDir = mkdtempSync(join(tmpdir(), 'llms-package-'));
    writePackageFile('src/components/Text/Text.story.tsx', "import mdx from './Text.mdx';");
    writePackageFile('src/components/Text/Text.mdx', '# Text\n\nUse Text for all copy.\n\n## Do\n\nKeep it short.');
    writePackageFile('src/components/Button/Button.story.tsx', "import mdx from './Button.mdx';");
    writePackageFile('src/components/Button/Button.mdx', '# Button\n\nClickable elements that trigger actions.');
  });

  afterEach(() => {
    rmSync(packageDir, { recursive: true, force: true });
  });

  it('adds the guidance to component pages', async () => {
    await generateLlmsFiles({ buildDir, packageDir });

    expect(readBuildFile('llms/foundations-text.md')).toContain(
      '## Guidance\n\nUse Text for all copy.\n\n### Do\n\nKeep it short.'
    );
    expect(readBuildFile('llms/utilities-usesplitter.md')).not.toContain('## Guidance');
  });

  it('includes the guidance in llms-full.txt', async () => {
    await generateLlmsFiles({ buildDir, packageDir });

    expect(readBuildFile('llms-full.txt')).toContain('\n### Guidance\n\nUse Text for all copy.');
  });

  it('describes a component in llms.txt from its guidance when the manifest has no description', async () => {
    await generateLlmsFiles({ buildDir, packageDir });

    expect(readBuildFile('llms.txt')).toContain(
      '- [Button](llms/inputs-button.md): Clickable elements that trigger actions.'
    );
  });

  it('turns links to the hosted Storybook into links between the generated pages', async () => {
    writePackageFile(
      'src/components/Text/Text.mdx',
      '# Text\n\nSee [Button](?path=/docs/inputs-button--docs) and [Stack](/docs/layout-stack--docs).'
    );

    await generateLlmsFiles({ buildDir, packageDir });

    expect(readBuildFile('llms/foundations-text.md')).toContain('See [Button](inputs-button.md) and Stack.');
    expect(readBuildFile('llms-full.txt')).toContain('See [Button](llms/inputs-button.md) and Stack.');
  });

  it('writes absolute links between the pages when a base URL is set', async () => {
    writePackageFile('src/components/Text/Text.mdx', '# Text\n\nSee [Button](/docs/inputs-button--docs).');

    await generateLlmsFiles({ buildDir, packageDir, baseUrl: 'https://example.test/ui/latest/' });

    const expectedLink = '[Button](https://example.test/ui/latest/llms/inputs-button.md)';
    expect(readBuildFile('llms/foundations-text.md')).toContain(expectedLink);
    expect(readBuildFile('llms-full.txt')).toContain(expectedLink);
  });

  it('reports how many components had guidance', async () => {
    await expect(generateLlmsFiles({ buildDir, packageDir })).resolves.toEqual({
      componentPages: 4,
      guidePages: 2,
      guidancePages: 2,
    });
  });
});
