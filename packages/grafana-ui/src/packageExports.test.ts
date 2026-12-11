import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import ts from 'typescript';

function productionSources(directory: string): string[] {
  return readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
    const path = join(directory, entry.name);
    if (entry.isDirectory()) {
      return productionSources(path);
    }
    return /\.tsx?$/.test(entry.name) && !/\.(test|story|stories)\./.test(entry.name) ? [path] : [];
  });
}

it('uses published Grafana package subpaths in production source and declarations', () => {
  const sourceOnlyImports = new Set<string>();
  const packagesDirectory = resolve(__dirname, '../..');
  for (const entry of readdirSync(packagesDirectory, { withFileTypes: true })) {
    if (!entry.isDirectory()) {
      continue;
    }
    const packageJson = join(packagesDirectory, entry.name, 'package.json');
    if (!existsSync(packageJson)) {
      continue;
    }
    const { name, exports: exportsMap } = JSON.parse(readFileSync(packageJson, 'utf8'));
    for (const [subpath, target] of Object.entries(exportsMap ?? {})) {
      if (
        target &&
        typeof target === 'object' &&
        Object.keys(target).every((condition) => condition === '@grafana-app/source')
      ) {
        sourceOnlyImports.add(subpath === '.' ? name : `${name}/${subpath.slice(2)}`);
      }
    }
  }
  const unpublishedImports: string[] = [];
  for (const file of productionSources(__dirname)) {
    for (const { fileName: specifier } of ts.preProcessFile(readFileSync(file, 'utf8')).importedFiles) {
      if (sourceOnlyImports.has(specifier)) {
        unpublishedImports.push(`${file.slice(resolve(__dirname).length + 1)}: ${specifier}`);
      }
    }
  }
  expect(unpublishedImports).toEqual([]);
});
