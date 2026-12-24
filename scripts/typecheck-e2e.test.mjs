import assert from 'node:assert/strict';
import { globSync } from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import ts from 'typescript';

const root = path.resolve(import.meta.dirname, '..');
const project = ts.getParsedCommandLineOfConfigFile(
  path.join(root, 'tsconfig.e2e.json'),
  {},
  {
    ...ts.sys,
    onUnRecoverableConfigFileDiagnostic: (error) => assert.fail(error.messageText),
  }
);

test('the Playwright project checks every dashboard layout spec and helper', () => {
  assert.deepEqual(project.errors, []);
  const files = globSync('e2e-playwright/dashboard-new-layouts/**/*.ts', { cwd: root });
  assert.ok(files.some((file) => file.endsWith('.spec.ts')));
  const included = new Set(project.fileNames.map(path.normalize));
  assert.deepEqual(
    files.filter((file) => !included.has(path.join(root, file))),
    []
  );
});

test('Playwright typechecking keeps strict and unused checks without emitting files', () => {
  assert.equal(project.options.strict, true);
  assert.equal(project.options.noUnusedLocals, true);
  assert.equal(project.options.noEmit, true);
});
