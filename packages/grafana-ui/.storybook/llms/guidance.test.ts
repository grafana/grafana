import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';

import { loadGuidance } from './guidance';
import { ComponentManifestEntry } from './types';

let workspaceDir: string;
let packageDir: string;

function writeWorkspaceFile(relativePath: string, content: string): void {
  const fullPath = join(workspaceDir, relativePath);
  mkdirSync(dirname(fullPath), { recursive: true });
  writeFileSync(fullPath, content);
}

function componentWithStoryAt(path: string): ComponentManifestEntry {
  return { id: 'inputs-example', name: 'Example', path, stories: [] };
}

beforeEach(() => {
  workspaceDir = mkdtempSync(join(tmpdir(), 'llms-guidance-'));
  packageDir = join(workspaceDir, 'ui');
  mkdirSync(packageDir);
});

afterEach(() => {
  rmSync(workspaceDir, { recursive: true, force: true });
});

describe('loadGuidance', () => {
  it('returns the cleaned content of the MDX file the story imports', async () => {
    writeWorkspaceFile('ui/src/Example/Example.story.tsx', "import mdx from './Example.mdx';\n\nexport default {};");
    writeWorkspaceFile(
      'ui/src/Example/Example.mdx',
      'import { Meta } from \'@storybook/addon-docs/blocks\';\n\n<Meta title="MDX|Example" />\n\n# Example\n\nUse it well.'
    );

    const guidance = await loadGuidance(componentWithStoryAt('./src/Example/Example.story.tsx'), packageDir);

    expect(guidance).toBe('# Example\n\nUse it well.');
  });

  it('follows a story path that leaves the package folder', async () => {
    writeWorkspaceFile('alerting/src/Badge.story.tsx', "import mdx from './Badge.mdx';");
    writeWorkspaceFile('alerting/src/Badge.mdx', '# Badge\n\nShows a state.');

    const guidance = await loadGuidance(componentWithStoryAt('../alerting/src/Badge.story.tsx'), packageDir);

    expect(guidance).toBe('# Badge\n\nShows a state.');
  });

  it('returns nothing when the story does not import an MDX file', async () => {
    writeWorkspaceFile('ui/src/Example/Example.story.tsx', "import { Example } from './Example';");

    await expect(
      loadGuidance(componentWithStoryAt('./src/Example/Example.story.tsx'), packageDir)
    ).resolves.toBeUndefined();
  });

  it('returns nothing when the story file does not exist', async () => {
    await expect(loadGuidance(componentWithStoryAt('./src/Missing.story.tsx'), packageDir)).resolves.toBeUndefined();
  });

  it('returns nothing when the imported MDX file does not exist', async () => {
    writeWorkspaceFile('ui/src/Example/Example.story.tsx', "import mdx from './Gone.mdx';");

    await expect(
      loadGuidance(componentWithStoryAt('./src/Example/Example.story.tsx'), packageDir)
    ).resolves.toBeUndefined();
  });

  it('returns nothing when the MDX file has no content left after cleaning', async () => {
    writeWorkspaceFile('ui/src/Example/Example.story.tsx', "import mdx from './Example.mdx';");
    writeWorkspaceFile(
      'ui/src/Example/Example.mdx',
      'import { Meta, ArgTypes } from \'@storybook/addon-docs/blocks\';\n\n<Meta title="MDX|Example" />\n\n<ArgTypes of={Example} />'
    );

    await expect(
      loadGuidance(componentWithStoryAt('./src/Example/Example.story.tsx'), packageDir)
    ).resolves.toBeUndefined();
  });
});
