import * as parser from '@typescript-eslint/parser';
import { RuleTester } from 'eslint';

import rule from '../rules/no-monaco.cjs';

RuleTester.setDefaultConfig({
  languageOptions: {
    ecmaVersion: 2022,
    sourceType: 'module',
    parser,
    parserOptions: {
      ecmaFeatures: {
        jsx: true,
      },
    },
  },
});

const ruleTester = new RuleTester();

const moduleError = (source) => ({ messageId: 'monacoModule', data: { source } });
const exportError = (name, source = '@grafana/ui') => ({ messageId: 'monacoExport', data: { name, source } });

ruleTester.run('no-monaco', rule, {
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
      name: 'namespace import that only uses non Monaco exports',
      code: "import * as ui from '@grafana/ui';\nconst button = ui.Button;\nconst stack = <ui.Stack />;\nconst { Box } = ui;",
    },
    {
      name: 'parameter that shadows a @grafana/ui namespace import',
      code: "import * as ui from '@grafana/ui';\nfunction render(ui) {\n  return ui.CodeEditor;\n}",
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
      errors: [
        {
          message:
            "Monaco is being phased out of Grafana, so 'monaco-editor' can't be used here. Use CodeMirrorEditor or CodeMirrorDiffEditor from @grafana/ui/unstable instead.",
        },
      ],
    },
    {
      name: 'type only import from a monaco-editor subpath',
      code: "import type * as monacoType from 'monaco-editor/esm/vs/editor/editor.api';",
      errors: [moduleError('monaco-editor/esm/vs/editor/editor.api')],
    },
    {
      name: 'side effect import from monaco-editor',
      code: "import 'monaco-editor/min/vs/editor/editor.main.css';",
      errors: [moduleError('monaco-editor/min/vs/editor/editor.main.css')],
    },
    {
      name: 'default import from @monaco-editor/react',
      code: "import Editor from '@monaco-editor/react';",
      errors: [moduleError('@monaco-editor/react')],
    },
    {
      name: 'scoped Monaco language package',
      code: "import { getKustoWorker } from '@kusto/monaco-kusto';",
      errors: [moduleError('@kusto/monaco-kusto')],
    },
    {
      name: 'unscoped Monaco language package',
      code: "import { promLanguageDefinition } from 'monaco-promql';",
      errors: [moduleError('monaco-promql')],
    },
    {
      name: 'third party Monaco wrapper package',
      code: "import MonacoEditor from 'react-monaco-editor';",
      errors: [moduleError('react-monaco-editor')],
    },
    {
      name: 'named re-export from monaco-editor',
      code: "export { editor } from 'monaco-editor';",
      errors: [moduleError('monaco-editor')],
    },
    {
      name: 'star re-export from monaco-editor',
      code: "export * from 'monaco-editor';",
      errors: [moduleError('monaco-editor')],
    },
    {
      name: 'dynamic import of @monaco-editor/react',
      code: "const loadEditor = () => import('@monaco-editor/react');",
      errors: [moduleError('@monaco-editor/react')],
    },
    {
      name: 'dynamic import with a static template literal',
      code: 'const loadMonaco = () => import(`monaco-editor`);',
      errors: [moduleError('monaco-editor')],
    },
    {
      name: 'dynamic import of Monaco languages with an interpolated path',
      code: 'const loadLanguage = (lang) => import(`monaco-editor/esm/vs/basic-languages/${lang}/${lang}`);',
      errors: [moduleError('monaco-editor/esm/vs/basic-languages/*/*')],
    },
    {
      name: 'require of monaco-editor',
      code: "const monaco = require('monaco-editor');",
      errors: [moduleError('monaco-editor')],
    },
    {
      name: 'bundled Monaco worker',
      code: "const worker = new Worker(new URL('monaco-editor/esm/vs/editor/editor.worker', import.meta.url));",
      errors: [moduleError('monaco-editor/esm/vs/editor/editor.worker')],
    },
    {
      name: 'inline type import from monaco-editor',
      code: "type StandaloneEditor = import('monaco-editor').editor.IStandaloneCodeEditor;",
      errors: [moduleError('monaco-editor')],
    },
    {
      name: 'TypeScript import equals require of monaco-editor',
      code: "import monaco = require('monaco-editor');",
      errors: [moduleError('monaco-editor')],
    },
    {
      name: 'module augmentation of monaco-editor',
      code: "declare module 'monaco-editor' {\n  export const extra: string;\n}",
      errors: [moduleError('monaco-editor')],
    },
    {
      name: 'CodeEditor from @grafana/ui',
      code: "import { CodeEditor } from '@grafana/ui';",
      errors: [
        {
          message:
            "'CodeEditor' from '@grafana/ui' is built on Monaco, which is being phased out of Grafana. Use CodeMirrorEditor or CodeMirrorDiffEditor from @grafana/ui/unstable instead.",
        },
      ],
    },
    {
      name: 'ReactMonacoEditor from @grafana/ui',
      code: "import { ReactMonacoEditor } from '@grafana/ui';",
      errors: [exportError('ReactMonacoEditor')],
    },
    {
      name: 'only the Monaco exports of a mixed @grafana/ui import',
      code: "import { Button, ReactMonacoDiffEditor, type ReactMonacoDiffEditorProps } from '@grafana/ui';",
      errors: [exportError('ReactMonacoDiffEditor'), exportError('ReactMonacoDiffEditorProps')],
    },
    {
      name: 'aliased CodeEditor import',
      code: "import { CodeEditor as JsonEditor } from '@grafana/ui';",
      errors: [exportError('CodeEditor')],
    },
    {
      name: 'type only Monaco types from @grafana/ui',
      code: "import type { Monaco, monacoTypes } from '@grafana/ui';",
      errors: [exportError('Monaco'), exportError('monacoTypes')],
    },
    {
      name: 'Monaco suggestion helpers from @grafana/ui',
      code: "import { CodeEditorSuggestionItemKind, variableSuggestionToCodeEditorSuggestion } from '@grafana/ui';",
      errors: [exportError('CodeEditorSuggestionItemKind'), exportError('variableSuggestionToCodeEditorSuggestion')],
    },
    {
      name: 'CodeEditorProps from @grafana/ui/internal',
      code: "import { type CodeEditorProps } from '@grafana/ui/internal';",
      errors: [exportError('CodeEditorProps', '@grafana/ui/internal')],
    },
    {
      name: 're-export of CodeEditor from @grafana/ui',
      code: "export { CodeEditor } from '@grafana/ui';",
      errors: [exportError('CodeEditor')],
    },
    {
      name: 'CodeEditor rendered through a @grafana/ui namespace import',
      code: "import * as ui from '@grafana/ui';\nconst editor = <ui.CodeEditor value={json} />;",
      errors: [exportError('CodeEditor')],
    },
    {
      name: 'namespace element with children is reported once',
      code: "import * as ui from '@grafana/ui';\nconst editor = <ui.CodeEditor value={json}>{children}</ui.CodeEditor>;",
      errors: [exportError('CodeEditor')],
    },
    {
      name: 'Monaco export destructured from a @grafana/ui namespace import',
      code: "import * as ui from '@grafana/ui';\nconst { Button, CodeEditor } = ui;",
      errors: [exportError('CodeEditor')],
    },
    {
      name: 'Monaco export destructured in an assignment',
      code: "import * as ui from '@grafana/ui';\nlet Editor;\n({ ReactMonacoEditor: Editor } = ui);",
      errors: [exportError('ReactMonacoEditor')],
    },
    {
      name: 'Monaco type through a @grafana/ui namespace import',
      code: "import * as ui from '@grafana/ui';\nlet editorApi: ui.Monaco;",
      errors: [exportError('Monaco')],
    },
    {
      name: 'computed Monaco member of a @grafana/ui namespace import',
      code: "import * as ui from '@grafana/ui';\nconst Editor = ui['ReactMonacoEditor'];",
      errors: [exportError('ReactMonacoEditor')],
    },
    {
      name: 'relative import of the grafana-ui Monaco implementation',
      code: "import { CodeEditor } from '../Monaco/CodeEditor';",
      errors: [moduleError('../Monaco/CodeEditor')],
    },
    {
      name: 'first party Monaco diff wrapper',
      code: "import { MonacoDiffEditor } from 'app/core/components/MonacoDiffEditor/MonacoDiffEditor';",
      errors: [moduleError('app/core/components/MonacoDiffEditor/MonacoDiffEditor')],
    },
    {
      name: 'lazy loaded first party Monaco module',
      code: "const Editor = lazy(() => import('./ReactMonacoEditor'));",
      errors: [moduleError('./ReactMonacoEditor')],
    },
  ],
});
