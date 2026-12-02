import { execFile } from 'node:child_process';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';

const ruleId = '@grafana/no-monaco';
const testsDir = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(testsDir, '../../..');

const newConsumers = [
  {
    filePath: 'public/app/features/new-feature/NewFeatureEditor.tsx',
    code: "import { CodeEditor } from '@grafana/ui';\n",
  },
  {
    filePath: 'packages/grafana-ui/src/components/NewEditor/NewEditor.tsx',
    code: "import { CodeEditor } from '../Monaco/CodeEditor';\n",
  },
];

let report;

beforeAll(async () => {
  const { stdout } = await promisify(execFile)(
    process.execPath,
    [path.join(testsDir, 'lint-monaco-allowlist.js'), JSON.stringify(newConsumers)],
    { cwd: repoRoot }
  );
  report = JSON.parse(stdout);
}, 120_000);

describe('no-monaco allowlist in eslint.config.js', () => {
  it('reports new Monaco consumers', () => {
    expect(report.probes).toEqual(
      newConsumers.map(({ filePath }) => ({
        filePath,
        reports: [expect.stringContaining('Use CodeMirrorEditor or CodeMirrorDiffEditor from @grafana/ui/unstable')],
      }))
    );
  });

  it('lets allowlisted files keep using Monaco', () => {
    const reportedEntries = report.entries.filter((entry) => entry.reportsWithAllowlist > 0).map(({ entry }) => entry);
    expect(reportedEntries).toEqual([]);
  });

  it('only lists files that still use Monaco', () => {
    const staleEntries = report.entries.filter((entry) => entry.reports === 0).map(({ entry }) => entry);
    expect(staleEntries).toEqual([]);
  });

  it('keeps Monaco exceptions out of eslint-suppressions.json', async () => {
    const suppressions = JSON.parse(await readFile(path.join(repoRoot, 'eslint-suppressions.json'), 'utf8'));
    const suppressedFiles = Object.keys(suppressions).filter((file) => ruleId in suppressions[file]);
    expect(suppressedFiles).toEqual([]);
  });
});
