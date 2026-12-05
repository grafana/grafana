import { readFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';

import { cleanMdx } from './clean-mdx';
import { ComponentManifestEntry } from './types';

const MDX_IMPORT_PATTERN = /import\s+\w+\s+from\s+['"](\.[^'"]*\.mdx)['"]/;

async function readFileIfExists(filePath: string): Promise<string | undefined> {
  try {
    return await readFile(filePath, 'utf8');
  } catch (error) {
    if (typeof error === 'object' && error !== null && 'code' in error && error.code === 'ENOENT') {
      return undefined;
    }
    throw error;
  }
}

export async function loadGuidance(component: ComponentManifestEntry, packageDir: string): Promise<string | undefined> {
  const storyPath = resolve(packageDir, component.path);
  const story = await readFileIfExists(storyPath);
  if (story === undefined) {
    return undefined;
  }

  const mdxImport = story.match(MDX_IMPORT_PATTERN)?.[1];
  if (!mdxImport) {
    return undefined;
  }

  const mdx = await readFileIfExists(resolve(dirname(storyPath), mdxImport));
  if (mdx === undefined) {
    return undefined;
  }

  return cleanMdx(mdx) || undefined;
}
