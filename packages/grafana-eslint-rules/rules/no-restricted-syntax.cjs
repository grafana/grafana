const createNoRestrictedSyntax = require('eslint-no-restricted/syntax');

// This is a bit different - instead of defining a custom rule manually, we use
// eslint-no-restricted to turn no-restricted-syntax config into actual eslint rules.
// This gives them individual rule names for suppression and reporting.

const monacoModule = String.raw`/^(?:@[^\x2f]+\x2f)?(?:[^\x2f.@][^\x2f]*-)?monaco(?:-|\x2f|$)|^@monaco-editor\x2f|(?:^|\x2f)(?:Monaco\x2f|(?:React)?Monaco[^\x2f]*$)/`;
const grafanaUiMonacoExport = `/^(?:${[
  'CodeEditor',
  'CodeEditorMonacoOptions',
  'CodeEditorSuggestionItem',
  'CodeEditorSuggestionItemKind',
  'Monaco',
  'MonacoEditor',
  'ReactMonacoDiffEditor',
  'ReactMonacoDiffEditorProps',
  'ReactMonacoEditor',
  'monacoTypes',
  'variableSuggestionToCodeEditorSuggestion',
].join('|')})$/`;
const grafanaUiNamespaceImport = 'ImportDeclaration[source.value="@grafana/ui"] > ImportNamespaceSpecifier';

/** @type {NonNullable<import('eslint').Linter.Plugin['rules']>} */
module.exports = createNoRestrictedSyntax(
  {
    name: 'no-plain-links',
    // value regex is to filter out whitespace-only text nodes (e.g. new lines and spaces in the JSX)
    selector: "JSXElement[openingElement.name.name='a'] > JSXText[value!=/^\\s*$/]",
    message: 'No bare anchor nodes containing only text. Use `TextLink` instead.',
  },
  {
    name: 'no-direct-local-storage-access',
    selector: 'Identifier[name=localStorage], MemberExpression[object.name=localStorage]',
    message: 'Direct usage of localStorage is not allowed. import store from @grafana/data instead',
  },
  {
    name: 'require-no-margin',
    selector: [
      'Program:has(ImportDeclaration[source.value="@grafana/ui"] ImportSpecifier[imported.name="Field"]) JSXOpeningElement[name.name="Field"]:not(:has(JSXAttribute[name.name="noMargin"]))',
      'Program:has(ImportDeclaration[source.value="@grafana/ui"] ImportSpecifier[imported.name="Card"]) JSXOpeningElement[name.name="Card"]:not(:has(JSXAttribute[name.name="noMargin"]))',
    ].join(', '),
    message:
      'Add noMargin prop this component to remove built-in margins. Use layout components like Stack or Grid with the gap prop instead for consistent spacing.',
  },
  {
    name: 'no-locale-compare',
    selector: 'CallExpression[callee.type="MemberExpression"][callee.property.name="localeCompare"]',
    message:
      'Using localeCompare() can cause performance issues when sorting large datasets. Consider using Intl.Collator for better performance when sorting arrays, or add an eslint-disable comment if sorting a small, known dataset.',
  },
  {
    /* eslint-disable @grafana/no-gf-form -- logic that implements the rule itself */
    name: 'no-gf-form',
    selector: 'Literal[value=/gf-form/], TemplateElement[value.cooked=/gf-form/]',
    message: 'gf-form usage has been deprecated. Use a component from @grafana/ui or custom CSS instead.',
    /* eslint-enable @grafana/no-gf-form */
  },
  {
    name: 'no-config-apps',
    selector: 'MemberExpression[object.name="config"][property.name="apps"]',
    message:
      'Usage of config.apps is not allowed. Use the function getAppPluginMetas or useAppPluginMetas from @grafana/runtime/internal instead',
  },
  {
    name: 'no-config-panels',
    selector: 'MemberExpression[object.name="config"][property.name="panels"]',
    message:
      'Usage of config.panels is not allowed. Use the function getPanelPluginMetas or usePanelPluginMetas from @grafana/runtime/internal instead',
  },
  {
    name: 'no-config-datasources',
    selector: 'MemberExpression[object.name="config"][property.name="datasources"]',
    message:
      'Usage of config.datasources is not allowed. Use getDataSourceInstanceSettings, getDataSourceInstanceList or the matching hooks from @grafana/runtime instead',
  },
  {
    name: 'no-config-feature-toggles',
    // Matches on the property rather than `object.name="config"` because the receiver is not always
    // called config - aliased imports and namespace imports reach the same map.
    selector: 'MemberExpression[property.name="featureToggles"]',
    message: 'Usage of legacy config.featureToggles is no longer allowed. Use OpenFeature feature flags instead.',
  },
  {
    name: 'no-direct-date-fns',
    selector: 'ImportDeclaration[source.value="date-fns"][importKind!="type"]',
    message: 'Use deep imports instead (e.g. date-fns/format) to avoid pulling in the entire library.',
  },
  {
    name: 'no-direct-create-monitoring-logger',
    selector: [
      'ImportDeclaration[source.value="@grafana/runtime"] > ImportSpecifier[imported.name="createMonitoringLogger"]',
      'Program:has(ImportDeclaration[source.value="@grafana/runtime"] > ImportDefaultSpecifier, ImportDeclaration[source.value="@grafana/runtime"] > ImportNamespaceSpecifier) MemberExpression[property.name="createMonitoringLogger"]',
    ].join(', '),
    message:
      'Direct usage of createMonitoringLogger is not allowed. Register your logger source in packages/grafana-runtime/src/services/logging/loggers.ts and use getLogger from @grafana/runtime/unstable instead.',
  },
  {
    name: 'zod-import-namespace',
    selector: [
      // Escape `/` as `\x2f` in the regex as esquery cannot handle an escaped literal slash.
      "ImportDeclaration[source.value=/^zod($|\\x2f)/]:not([source.value='zod/mini'])",
      "ImportDeclaration[source.value='zod/mini']:not([specifiers.length=1]:has(> ImportNamespaceSpecifier[local.name='z']))",
    ].join(', '),
    message: "Zod imports must use exactly `import * as z from 'zod/mini'` or `import type * as z from 'zod/mini'`.",
  },
  {
    name: 'no-get-data-source-srv',
    selector: [
      'ImportDeclaration[source.value="@grafana/runtime"] > ImportSpecifier[imported.name="getDataSourceSrv"]',
      'Program:has(ImportDeclaration[source.value="@grafana/runtime"] > ImportDefaultSpecifier, ImportDeclaration[source.value="@grafana/runtime"] > ImportNamespaceSpecifier) MemberExpression[property.name="getDataSourceSrv"]',
    ].join(', '),
    message:
      'getDataSourceSrv is being phased out in Grafana core. Use the async data source APIs from @grafana/runtime instead (getDataSourceInstance, getDataSourceInstanceSettings, getDataSourceInstanceList). See the migration guide https://github.com/grafana/grafana/issues/125083.',
  },
  {
    name: 'no-monaco',
    selector: [
      `ImportDeclaration[source.value=${monacoModule}]`,
      `ExportNamedDeclaration[source.value=${monacoModule}]`,
      `ExportAllDeclaration[source.value=${monacoModule}]`,
      `ImportExpression[source.value=${monacoModule}]`,
      `ImportExpression[source.quasis.0.value.cooked=${monacoModule}]`,
      `CallExpression[callee.name="require"][arguments.0.value=${monacoModule}]`,
      `NewExpression[callee.name="URL"][arguments.1.object.meta.name="import"][arguments.1.property.name="url"][arguments.0.value=${monacoModule}]`,
      `TSImportType[source.value=${monacoModule}]`,
      `TSExternalModuleReference[expression.value=${monacoModule}]`,
      `TSModuleDeclaration[id.value=${monacoModule}]`,
      `ImportDeclaration[source.value="@grafana/ui"] > ImportSpecifier[imported.name=${grafanaUiMonacoExport}]`,
      `ExportNamedDeclaration[source.value="@grafana/ui"] > ExportSpecifier[local.name=${grafanaUiMonacoExport}]`,
      'ImportDeclaration[source.value="@grafana/ui/internal"] > ImportSpecifier[imported.name="CodeEditorProps"]',
      `Program:has(${grafanaUiNamespaceImport}) MemberExpression[property.name=${grafanaUiMonacoExport}]`,
      `Program:has(${grafanaUiNamespaceImport}) JSXOpeningElement > JSXMemberExpression[property.name=${grafanaUiMonacoExport}]`,
      `Program:has(${grafanaUiNamespaceImport}) TSQualifiedName[right.name=${grafanaUiMonacoExport}]`,
    ].join(', '),
    message:
      'Monaco is being phased out of Grafana, including CodeEditor, ReactMonacoEditor and ReactMonacoDiffEditor from @grafana/ui. Use CodeMirrorEditor or CodeMirrorDiffEditor from @grafana/ui/unstable instead.',
  }
);
