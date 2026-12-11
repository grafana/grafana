import { jsonLanguage } from '@codemirror/lang-json';
import { ensureSyntaxTree } from '@codemirror/language';
import { type Diagnostic, forEachDiagnostic, linter } from '@codemirror/lint';
import { type EditorState } from '@codemirror/state';
import { type SyntaxNode, type Tree } from '@lezer/common';
import { Draft07, draft07Config, type ErrorData, type JsonError, type JsonSchema } from 'json-schema-library';

import themeJsonSchema from '@grafana/data/themes/schema.generated.json';
import { t } from '@grafana/i18n';

const valueNodes = new Set(['Object', 'Array', 'String', 'Number', 'True', 'False', 'Null']);
const flaggedText = new WeakMap<Diagnostic, string>();

const draft = new Draft07(themeJsonSchema, {
  errors: Object.fromEntries(
    Object.entries(draft07Config.errors).map(([name, create]) => [
      name,
      (data: ErrorData) => ({ ...create(getMessageData(data)), data }),
    ])
  ),
});

export const themeSchemaLinter = linter(
  ({ state }) => {
    const text = state.doc.toString();
    const tree = ensureSyntaxTree(state, state.doc.length, 100) ?? jsonLanguage.parser.parse(text);
    let value: unknown;
    try {
      value = JSON.parse(text);
    } catch (error) {
      return [getSyntaxDiagnostic(tree, error), ...getCarriedDiagnostics(state)];
    }
    return getSchemaDiagnostics(tree, text, value);
  },
  { delay: 500 }
);

function getSyntaxDiagnostic(tree: Tree, error: unknown): Diagnostic {
  const message = error instanceof Error ? error.message : String(error);
  const cursor = tree.cursor();
  do {
    if (cursor.type.isError) {
      return { from: cursor.from, to: cursor.to, severity: 'error', message };
    }
  } while (cursor.next());
  return { from: 0, to: 0, severity: 'error', message };
}

function getCarriedDiagnostics(state: EditorState): Diagnostic[] {
  const carried: Diagnostic[] = [];
  forEachDiagnostic(state, (diagnostic, from, to) => {
    const flagged = flaggedText.get(diagnostic);
    if (flagged !== undefined && state.sliceDoc(from, to) === flagged) {
      carried.push(track({ ...diagnostic, from, to }, flagged));
    }
  });
  return carried;
}

function getSchemaDiagnostics(tree: Tree, text: string, value: unknown): Diagnostic[] {
  let errors: JsonError[];
  try {
    errors = draft.validate(value).flatMap(expandAnyOf);
  } catch {
    return [];
  }
  const root = tree.topNode.firstChild ?? tree.topNode;
  const source = t('theme-playground.diagnostic-source', 'Theme schema');
  return errors.map((error) => {
    const { from, to } = getErrorRange(root, text, error);
    const severity = error.name === 'NoAdditionalPropertiesError' ? 'warning' : 'error';
    return track({ from, to, severity, message: error.message, source }, text.slice(from, to));
  });
}

function expandAnyOf(error: JsonError): JsonError[] {
  const { anyOf, value, pointer } = error.data;
  if (error.name !== 'AnyOfError' || !Array.isArray(anyOf) || anyOf.length === 0) {
    return [error];
  }
  const candidates = anyOf.map((schema: JsonSchema) => draft.validate(value, schema, pointer));
  return candidates.reduce((best, errors) => (errors.length < best.length ? errors : best)).flatMap(expandAnyOf);
}

function getErrorRange(root: SyntaxNode, text: string, error: JsonError): { from: number; to: number } {
  let node = root;
  for (const segment of String(error.data.pointer).split('/').slice(1)) {
    const child = getChild(node, text, segment);
    if (!child) {
      break;
    }
    node = child.value;
  }
  const openingBrace = { from: node.from, to: node.from + 1 };
  if (error.name === 'NoAdditionalPropertiesError') {
    return getChild(node, text, String(error.data.property))?.key ?? openingBrace;
  }
  return error.name === 'RequiredPropertyError' ? openingBrace : node;
}

function getChild(node: SyntaxNode, text: string, segment: string) {
  if (node.name === 'Array') {
    let index = Number(segment);
    for (let child = node.firstChild; child; child = child.nextSibling) {
      if (valueNodes.has(child.name) && index-- === 0) {
        return { key: undefined, value: child };
      }
    }
    return undefined;
  }
  let match: { key: SyntaxNode; value: SyntaxNode } | undefined;
  for (const property of node.getChildren('Property')) {
    const key = property.getChild('PropertyName');
    const value = property.lastChild;
    if (key && value && valueNodes.has(value.name) && JSON.parse(text.slice(key.from, key.to)) === segment) {
      match = { key, value };
    }
  }
  return match;
}

function getMessageData(data: ErrorData): ErrorData {
  const summarized = Object.entries(data).map(([key, value]) => [key, key === 'values' ? value : summarize(value)]);
  return {
    ...Object.fromEntries(summarized),
    pointer: data.pointer.replace(/^#(?=\/)/, ''),
    schema: data.schema,
    value: summarize(data.value),
  };
}

function summarize(value: unknown): unknown {
  if (value !== null && typeof value === 'object') {
    return Array.isArray(value) ? '[…]' : '{…}';
  }
  return typeof value === 'string' && value.length > 40 ? `${Array.from(value).slice(0, 40).join('')}…` : value;
}

function track(diagnostic: Diagnostic, flagged: string): Diagnostic {
  flaggedText.set(diagnostic, flagged);
  return diagnostic;
}
