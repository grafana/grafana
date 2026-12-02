import { ESLint } from 'eslint';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const ruleId = '@grafana/no-monaco';
const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');
const probes = JSON.parse(process.argv[2] ?? '[]');

const { default: config } = await import(pathToFileURL(path.join(repoRoot, 'eslint.config.js')).href);
const allowlistBlock = config.find((block) => block.name === 'grafana/monaco-allowlist');
if (!allowlistBlock) {
  throw new Error('eslint.config.js has no grafana/monaco-allowlist block');
}
const allowlist = allowlistBlock.files;

const options = {
  cwd: repoRoot,
  errorOnUnmatchedPattern: false,
  ruleFilter: (rule) => rule.ruleId === ruleId,
};
const repoConfig = new ESLint(options);
const withoutAllowlist = new ESLint({
  ...options,
  overrideConfigFile: true,
  overrideConfig: config.filter((block) => block !== allowlistBlock),
});

const getReports = (results) =>
  results
    .flatMap((result) => result.messages)
    .filter((message) => message.ruleId === ruleId)
    .map((message) => message.message);

const entries = [];
for (const entry of allowlist) {
  const unrestricted = await withoutAllowlist.lintFiles([entry]);
  entries.push({
    entry,
    files: unrestricted.length,
    reports: getReports(unrestricted).length,
    reportsWithAllowlist: getReports(await repoConfig.lintFiles([entry])).length,
  });
}

const probeResults = [];
for (const probe of probes) {
  const results = await repoConfig.lintText(probe.code, { filePath: path.join(repoRoot, probe.filePath) });
  probeResults.push({ filePath: probe.filePath, reports: getReports(results) });
}

process.stdout.write(JSON.stringify({ entries, probes: probeResults }));
