import { readdirSync, readFileSync } from 'node:fs';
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

it('uses published @grafana/data subpaths in production source and declarations', () => {
  const unpublishedImports: string[] = [];
  for (const file of productionSources(__dirname)) {
    for (const { fileName: specifier } of ts.preProcessFile(readFileSync(file, 'utf8')).importedFiles) {
      if (!specifier.startsWith('@grafana/data/')) {
        continue;
      }
      const subpath = specifier.slice('@grafana/data/'.length);
      const packageJson = resolve(__dirname, '../../grafana-data/package.json');
      const { exports: exportsMap } = JSON.parse(readFileSync(packageJson, 'utf8'));
      const key = `./${subpath}`;
      const target = exportsMap?.[key];
      if (
        target &&
        typeof target === 'object' &&
        Object.keys(target).every((condition) => condition === '@grafana-app/source')
      ) {
        unpublishedImports.push(`${file.slice(resolve(__dirname).length + 1)}: ${specifier}`);
      }
    }
  }
  expect(unpublishedImports).toEqual([]);
});
