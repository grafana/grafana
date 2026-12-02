import * as parser from '@typescript-eslint/parser';
import { RuleTester } from 'eslint';

import noRestrictedSyntax from '../rules/no-restricted-syntax.cjs';

RuleTester.setDefaultConfig({
  languageOptions: {
    ecmaVersion: 2020,
    sourceType: 'module',
    parser,
  },
});

const ruleTester = new RuleTester();

const rule = noRestrictedSyntax.rules['no-direct-create-monitoring-logger'];
const zodImportNamespaceRule = noRestrictedSyntax.rules['zod-import-namespace'];

const expectedMessage =
  'Direct usage of createMonitoringLogger is not allowed. Register your logger source in packages/grafana-runtime/src/services/logging/loggers.ts and use getLogger from @grafana/runtime/unstable instead.';
const expectedZodImportMessage =
  "Zod imports must use exactly `import * as z from 'zod/mini'` or `import type * as z from 'zod/mini'`.";

ruleTester.run('no-direct-create-monitoring-logger', rule, {
  valid: [
    {
      name: 'getLogger from @grafana/runtime/unstable',
      code: `import { getLogger } from '@grafana/runtime/unstable';`,
    },
    {
      name: 'other named imports from @grafana/runtime',
      code: `import { config, type MonitoringLogger } from '@grafana/runtime';`,
    },
    {
      name: 'createMonitoringLogger imported from a relative path (registry use)',
      code: `import { createMonitoringLogger } from '../../utils/logging';`,
    },
  ],
  invalid: [
    {
      name: 'createMonitoringLogger imported from @grafana/runtime',
      code: `import { createMonitoringLogger } from '@grafana/runtime';`,
      errors: [{ message: expectedMessage }],
    },
    {
      name: 'aliased createMonitoringLogger import from @grafana/runtime',
      code: `import { createMonitoringLogger as cml } from '@grafana/runtime';`,
      errors: [{ message: expectedMessage }],
    },
    {
      name: 'createMonitoringLogger alongside other imports — only one error',
      code: `import { config, createMonitoringLogger, type MonitoringLogger } from '@grafana/runtime';`,
      errors: [{ message: expectedMessage }],
    },
    {
      name: 'runtime import from @grafana/runtime',
      code: `import runtime from '@grafana/runtime'; const logger = runtime.createMonitoringLogger('my-logger');`,
      errors: [{ message: expectedMessage }],
    },
    {
      name: 'runtime star import from @grafana/runtime',
      code: `import * as runtime from '@grafana/runtime'; const logger = runtime.createMonitoringLogger('my-logger');`,
      errors: [{ message: expectedMessage }],
    },
  ],
});

ruleTester.run('zod-import-namespace', zodImportNamespaceRule, {
  valid: [
    {
      name: 'value namespace import named z',
      code: "import * as z from 'zod/mini';",
    },
    {
      name: 'type namespace import named z',
      code: "import type * as z from 'zod/mini';",
    },
    {
      name: 'non-zod imports are ignored',
      code: "import { z } from 'other-lib';",
    },
  ],
  invalid: [
    {
      name: 'named import is disallowed',
      code: "import { z } from 'zod/mini';",
      errors: [{ message: expectedZodImportMessage }],
    },
    {
      name: 'default import is disallowed',
      code: "import z from 'zod/mini';",
      errors: [{ message: expectedZodImportMessage }],
    },
    {
      name: 'namespace alias different from z is disallowed',
      code: "import * as zod from 'zod/mini';",
      errors: [{ message: expectedZodImportMessage }],
    },
    {
      name: 'type named import is disallowed',
      code: "import type { ZodMiniType } from 'zod/mini';",
      errors: [{ message: expectedZodImportMessage }],
    },
    {
      name: 'mixed specifiers are disallowed',
      code: "import z, * as zns from 'zod';",
      errors: [{ message: expectedZodImportMessage }],
    },
    {
      name: 'side effect import is disallowed',
      code: "import 'zod/mini';",
      errors: [{ message: expectedZodImportMessage }],
    },
    {
      name: 'namespace import from zod root is disallowed',
      code: "import * as z from 'zod';",
      errors: [{ message: expectedZodImportMessage }],
    },
    {
      name: 'named import from zod root is disallowed',
      code: "import { z } from 'zod';",
      errors: [{ message: expectedZodImportMessage }],
    },
    {
      name: 'namespace alias from zod subpath different from z is disallowed',
      code: "import * as zod from 'zod/v4';",
      errors: [{ message: expectedZodImportMessage }],
    },
  ],
});

const featureTogglesRule = noRestrictedSyntax.rules['no-config-feature-toggles'];
ruleTester.run('no-config-feature-toggles', featureTogglesRule, {
  valid: [
    {
      name: 'OpenFeature hook',
      code: `const enabled = useFlagOtelLogsFormatting();`,
    },
    {
      name: 'OpenFeature client outside React',
      code: `const enabled = getFeatureFlagClient().getBooleanValue(FlagKeys.OtelLogsFormatting, false);`,
    },
    {
      name: 'keyof FeatureToggles type reference',
      code: `function f(flags: Array<keyof FeatureToggles>) {}`,
    },
    {
      name: 'featureToggles as an object literal key',
      code: `const cfg = { featureToggles: { someFlag: true } };`,
    },
    {
      name: 'unrelated config property',
      code: `const url = config.appSubUrl;`,
    },
  ],
  invalid: [
    {
      name: 'direct dot access',
      code: `if (config.featureToggles.someFlag) {}`,
      errors: 1,
    },
    {
      name: 'bracket access with a string literal (dotted flag name)',
      code: `const on = config.featureToggles['alerting.rulesAPIV2'];`,
      errors: 1,
    },
    {
      name: 'bracket access with a variable key',
      code: `const on = config.featureToggles[BATCH_API_FLAG];`,
      errors: 1,
    },
    {
      name: 'aliased receiver from an aliased import',
      code: `const on = grafanaConfig.featureToggles.vizActionsAuth;`,
      errors: 1,
    },
    {
      name: 'renamed local binding',
      code: `if (cfg.featureToggles.alertingNavigationV2) {}`,
      errors: 1,
    },
    {
      name: 'namespace import receiver',
      code: `if (runtime.config.featureToggles.someFlag) {}`,
      errors: 1,
    },
    {
      name: 'optional chaining',
      code: `const on = config.featureToggles?.alertingJiraIntegration;`,
      errors: 1,
    },
    {
      name: 'optional chaining on both links',
      code: `const on = config?.featureToggles?.sqlExpressions;`,
      errors: 1,
    },
    {
      name: 'aliasing the whole map',
      code: `const featureToggles = config.featureToggles || {};`,
      errors: 1,
    },
  ],
});

const monacoRule = noRestrictedSyntax.rules['no-monaco'];
const monacoError = {
  message:
    'Monaco is being phased out of Grafana, including CodeEditor, ReactMonacoEditor and ReactMonacoDiffEditor from @grafana/ui. Use CodeMirrorEditor or CodeMirrorDiffEditor from @grafana/ui/unstable instead.',
};
ruleTester.run('no-monaco', monacoRule, {
  valid: [
    {
      name: 'CodeMirror editors from @grafana/ui/unstable',
      code: "import { CodeMirrorDiffEditor, CodeMirrorEditor } from '@grafana/ui/unstable';",
    },
    {
      name: 'other @grafana/ui exports',
      code: "import { Button, Stack, useStyles2 } from '@grafana/ui';",
    },
    {
      name: 'a local module that happens to export CodeEditor',
      code: "import { CodeEditor } from './CodeEditor';",
    },
    {
      name: 'Monaco export names from another package',
      code: "import { CodeEditor, Monaco } from 'some-other-editor';",
    },
    {
      name: 'editor agnostic module stored next to the Monaco diff wrapper',
      code: "import { InlineDiffToggle } from '../MonacoDiffEditor/inlineDiffPreference';",
    },
    {
      name: 'Monaco runtime setup for external plugins',
      code: "import getDefaultMonacoLanguages from '../lib/monaco-languages';\nimport { setMonacoEnv } from './core/monacoEnv';",
    },
    {
      name: 'path alias whose later segment mentions monaco',
      code: "import getDefaultMonacoLanguages from 'lib/monaco-languages';",
    },
    {
      name: 'Monaco language registry from @grafana/data',
      code: "import { monacoLanguageRegistry } from '@grafana/data';",
    },
    {
      name: 'Monaco language registry re-exported inside @grafana/data',
      code: "export { monacoLanguageRegistry } from './monaco/languageRegistry';",
    },
    {
      name: 'interpolated dynamic import of a local module',
      code: 'const loadLocale = (locale) => import(`./locales/${locale}/grafana.json`);',
    },
    {
      name: 'bundled worker that is not Monaco',
      code: "const worker = new Worker(new URL('./search.worker', import.meta.url));",
    },
    {
      name: 'URL that the bundler does not resolve',
      code: "const docs = new URL('monaco-editor', 'https://example.com/packages/');",
    },
    {
      name: 'module declaration that is not Monaco',
      code: "declare module '*.svg' {\n  const src: string;\n  export default src;\n}",
    },
    {
      name: 'namespace import that only uses non Monaco exports',
      filename: 'Editor.tsx',
      code: "import * as ui from '@grafana/ui';\nconst button = ui.Button;\nconst stack = <ui.Stack />;",
    },
    {
      name: 'Monaco export names read from a non namespace object',
      code: 'const editor = props.CodeEditor;',
    },
    {
      name: 'namespace re-export of @grafana/ui',
      code: "export * from '@grafana/ui';",
    },
    {
      name: 'dynamic import of @grafana/ui',
      code: "const ui = import('@grafana/ui');",
    },
  ],
  invalid: [
    {
      name: 'namespace import of monaco-editor',
      code: "import * as monaco from 'monaco-editor';",
      errors: [monacoError],
    },
    {
      name: 'type only import from a monaco-editor subpath',
      code: "import type * as monacoType from 'monaco-editor/esm/vs/editor/editor.api';",
      errors: [monacoError],
    },
    {
      name: 'side effect import from monaco-editor',
      code: "import 'monaco-editor/min/vs/editor/editor.main.css';",
      errors: [monacoError],
    },
    {
      name: 'default import from @monaco-editor/react',
      code: "import Editor from '@monaco-editor/react';",
      errors: [monacoError],
    },
    {
      name: 'scoped Monaco language package',
      code: "import { getKustoWorker } from '@kusto/monaco-kusto';",
      errors: [monacoError],
    },
    {
      name: 'unscoped Monaco language package',
      code: "import { promLanguageDefinition } from 'monaco-promql';",
      errors: [monacoError],
    },
    {
      name: 'third party Monaco wrapper package',
      code: "import MonacoEditor from 'react-monaco-editor';",
      errors: [monacoError],
    },
    {
      name: 'named re-export from monaco-editor',
      code: "export { editor } from 'monaco-editor';",
      errors: [monacoError],
    },
    {
      name: 'star re-export from monaco-editor',
      code: "export * from 'monaco-editor';",
      errors: [monacoError],
    },
    {
      name: 'dynamic import of @monaco-editor/react',
      code: "const loadEditor = () => import('@monaco-editor/react');",
      errors: [monacoError],
    },
    {
      name: 'dynamic import with a static template literal',
      code: 'const loadMonaco = () => import(`monaco-editor`);',
      errors: [monacoError],
    },
    {
      name: 'dynamic import of Monaco languages with an interpolated path',
      code: 'const loadLanguage = (lang) => import(`monaco-editor/esm/vs/basic-languages/${lang}/${lang}`);',
      errors: [monacoError],
    },
    {
      name: 'require of monaco-editor',
      code: "const monaco = require('monaco-editor');",
      errors: [monacoError],
    },
    {
      name: 'bundled Monaco worker',
      code: "const worker = new Worker(new URL('monaco-editor/esm/vs/editor/editor.worker', import.meta.url));",
      errors: [monacoError],
    },
    {
      name: 'inline type import from monaco-editor',
      code: "type StandaloneEditor = import('monaco-editor').editor.IStandaloneCodeEditor;",
      errors: [monacoError],
    },
    {
      name: 'TypeScript import equals require of monaco-editor',
      code: "import monaco = require('monaco-editor');",
      errors: [monacoError],
    },
    {
      name: 'module augmentation of monaco-editor',
      code: "declare module 'monaco-editor' {\n  export const extra: string;\n}",
      errors: [monacoError],
    },
    {
      name: 'CodeEditor from @grafana/ui',
      code: "import { CodeEditor } from '@grafana/ui';",
      errors: [monacoError],
    },
    {
      name: 'ReactMonacoEditor from @grafana/ui',
      code: "import { ReactMonacoEditor } from '@grafana/ui';",
      errors: [monacoError],
    },
    {
      name: 'only the Monaco exports of a mixed @grafana/ui import',
      code: "import { Button, ReactMonacoDiffEditor, type ReactMonacoDiffEditorProps } from '@grafana/ui';",
      errors: [monacoError, monacoError],
    },
    {
      name: 'aliased CodeEditor import',
      code: "import { CodeEditor as JsonEditor } from '@grafana/ui';",
      errors: [monacoError],
    },
    {
      name: 'type only Monaco types from @grafana/ui',
      code: "import type { Monaco, monacoTypes } from '@grafana/ui';",
      errors: [monacoError, monacoError],
    },
    {
      name: 'Monaco suggestion helpers from @grafana/ui',
      code: "import { CodeEditorSuggestionItemKind, variableSuggestionToCodeEditorSuggestion } from '@grafana/ui';",
      errors: [monacoError, monacoError],
    },
    {
      name: 'CodeEditorProps from @grafana/ui/internal',
      code: "import { type CodeEditorProps } from '@grafana/ui/internal';",
      errors: [monacoError],
    },
    {
      name: 're-export of CodeEditor from @grafana/ui',
      code: "export { CodeEditor } from '@grafana/ui';",
      errors: [monacoError],
    },
    {
      name: 'Monaco member of a @grafana/ui namespace import',
      code: "import * as ui from '@grafana/ui';\nconst Editor = ui.ReactMonacoEditor;",
      errors: [monacoError],
    },
    {
      name: 'CodeEditor rendered through a @grafana/ui namespace import',
      filename: 'Editor.tsx',
      code: "import * as ui from '@grafana/ui';\nconst editor = <ui.CodeEditor value={json} />;",
      errors: [monacoError],
    },
    {
      name: 'namespace element with children is reported once',
      filename: 'Editor.tsx',
      code: "import * as ui from '@grafana/ui';\nconst editor = <ui.CodeEditor value={json}>{children}</ui.CodeEditor>;",
      errors: [monacoError],
    },
    {
      name: 'Monaco type through a @grafana/ui namespace import',
      code: "import * as ui from '@grafana/ui';\nlet editorApi: ui.Monaco;",
      errors: [monacoError],
    },
    {
      name: 'relative import of the grafana-ui Monaco implementation',
      code: "import { CodeEditor } from '../Monaco/CodeEditor';",
      errors: [monacoError],
    },
    {
      name: 'first party Monaco diff wrapper',
      code: "import { MonacoDiffEditor } from 'app/core/components/MonacoDiffEditor/MonacoDiffEditor';",
      errors: [monacoError],
    },
    {
      name: 'lazy loaded first party Monaco module',
      code: "const Editor = lazy(() => import('./ReactMonacoEditor'));",
      errors: [monacoError],
    },
  ],
});
