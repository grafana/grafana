import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';

import { buildSections, renderComponentPage, renderGuidePage, renderLlmsFullTxt, renderLlmsTxt } from './render';
import { ComponentsManifest, DocsManifest, StoryIndex } from './types';

const DEFAULT_TITLE = 'Grafana UI';
const DEFAULT_SUMMARY =
  'Reusable React components and guidelines for contributing to Grafana and building plugins. Each link goes to a markdown page with usage, props and examples.';
const SAFE_PAGE_ID_PATTERN = /^[A-Za-z0-9][\w.-]*$/;

export interface GenerateLlmsFilesOptions {
  buildDir: string;
  baseUrl?: string;
  title?: string;
  summary?: string;
}

export interface GenerateLlmsFilesResult {
  componentPages: number;
  guidePages: number;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isComponentsManifest(value: unknown): value is ComponentsManifest {
  return isRecord(value) && isRecord(value.components);
}

function isDocsManifest(value: unknown): value is DocsManifest {
  return isRecord(value) && isRecord(value.docs);
}

function isStoryIndex(value: unknown): value is StoryIndex {
  return isRecord(value) && isRecord(value.entries);
}

async function readJsonFile<T>(
  filePath: string,
  fileName: string,
  requiredKey: string,
  isExpectedShape: (value: unknown) => value is T
): Promise<T> {
  let raw: string;
  try {
    raw = await readFile(filePath, 'utf8');
  } catch {
    throw new Error(
      `Cannot read ${fileName}. Run "storybook build" with features.componentsManifest enabled before generating llms files.`
    );
  }

  const parsed: unknown = JSON.parse(raw);
  if (!isExpectedShape(parsed)) {
    throw new Error(`${fileName} has no "${requiredKey}" entry. The manifest format may have changed.`);
  }
  return parsed;
}

function assertSafePageId(pageId: string): void {
  if (!SAFE_PAGE_ID_PATTERN.test(pageId)) {
    throw new Error(`Unsafe page id "${pageId}" in the manifests.`);
  }
}

export async function generateLlmsFiles({
  buildDir,
  baseUrl,
  title = DEFAULT_TITLE,
  summary = DEFAULT_SUMMARY,
}: GenerateLlmsFilesOptions): Promise<GenerateLlmsFilesResult> {
  const [components, docs, index] = await Promise.all([
    readJsonFile(join(buildDir, 'manifests', 'components.json'), 'components.json', 'components', isComponentsManifest),
    readJsonFile(join(buildDir, 'manifests', 'docs.json'), 'docs.json', 'docs', isDocsManifest),
    readJsonFile(join(buildDir, 'index.json'), 'index.json', 'entries', isStoryIndex),
  ]);

  const sections = buildSections({ components, docs, index, baseUrl });

  const componentsById = new Map(Object.values(components.components).map((component) => [component.id, component]));
  const guidesById = new Map(Object.values(docs.docs).map((doc) => [doc.id, doc]));

  const pages: Array<{ pageId: string; markdown: string }> = [];
  let componentPages = 0;
  let guidePages = 0;
  for (const { pageId } of sections.flatMap((section) => section.links)) {
    if (!pageId) {
      continue;
    }
    assertSafePageId(pageId);

    const component = componentsById.get(pageId);
    const guide = guidesById.get(pageId);
    if (component) {
      pages.push({ pageId, markdown: renderComponentPage(component) });
      componentPages += 1;
    } else if (guide) {
      pages.push({ pageId, markdown: renderGuidePage(guide) });
      guidePages += 1;
    }
  }

  await mkdir(join(buildDir, 'llms'), { recursive: true });
  await Promise.all([
    writeFile(join(buildDir, 'llms.txt'), renderLlmsTxt({ title, summary, sections })),
    writeFile(
      join(buildDir, 'llms-full.txt'),
      renderLlmsFullTxt({ title, summary, pages: pages.map(({ markdown }) => markdown) })
    ),
    ...pages.map(({ pageId, markdown }) => writeFile(join(buildDir, 'llms', `${pageId}.md`), markdown)),
  ]);

  return { componentPages, guidePages };
}
