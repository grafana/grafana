// @ts-check
/** @typedef {import('@typescript-eslint/utils').TSESTree.Node} Node */
/** @typedef {import('@typescript-eslint/utils').TSESTree.Identifier} Identifier */
/** @typedef {import('@typescript-eslint/utils').TSESTree.StringLiteral} StringLiteral */
/** @typedef {import('@typescript-eslint/utils').TSESTree.ObjectPattern} ObjectPattern */
/** @typedef {import('@typescript-eslint/utils').TSESTree.ImportDeclaration} ImportDeclaration */
/** @typedef {import('@typescript-eslint/utils').TSESTree.ExportNamedDeclaration} ExportNamedDeclaration */
/** @typedef {{ node: Node, name: string | undefined }} NamespaceMember */
const { ESLintUtils, AST_NODE_TYPES } = require('@typescript-eslint/utils');

const createRule = ESLintUtils.RuleCreator(
  (name) => `https://github.com/grafana/grafana/blob/main/packages/grafana-eslint-rules/README.md#${name}`
);

const replacement = 'Use CodeMirrorEditor or CodeMirrorDiffEditor from @grafana/ui/unstable instead.';

const mentionsMonaco = /monaco/i;
const monacoPackageName = /(?:^|[@/-])monaco(?:[-/]|$)/;
const firstPartyMonacoModule = /(?:^|\/)(?:Monaco\/|(?:React)?Monaco[^/]*$)/;

const monacoExportsBySource = new Map([
  [
    '@grafana/ui',
    new Set([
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
    ]),
  ],
  ['@grafana/ui/internal', new Set(['CodeEditorProps'])],
]);

/**
 * @param {string} source
 */
function getPackageName(source) {
  if (source.startsWith('.') || source.startsWith('/')) {
    return undefined;
  }
  const segments = source.split('/');
  return source.startsWith('@') ? segments.slice(0, 2).join('/') : segments[0];
}

/**
 * @param {string} source
 */
function isMonacoModule(source) {
  if (!mentionsMonaco.test(source)) {
    return false;
  }
  const packageName = getPackageName(source);
  return (packageName !== undefined && monacoPackageName.test(packageName)) || firstPartyMonacoModule.test(source);
}

/**
 * @param {Identifier | StringLiteral} node
 */
const getName = (node) => (node.type === AST_NODE_TYPES.Identifier ? node.name : node.value);

/**
 * @param {Node | null | undefined} node
 * @returns {string | undefined}
 */
function getStaticString(node) {
  if (node?.type === AST_NODE_TYPES.Literal && typeof node.value === 'string') {
    return node.value;
  }
  if (node?.type === AST_NODE_TYPES.TemplateLiteral && node.expressions.length === 0) {
    return node.quasis[0].value.cooked ?? undefined;
  }
  return undefined;
}

/**
 * @param {Node | null | undefined} node
 * @returns {string | undefined}
 */
function getModuleSource(node) {
  if (node?.type === AST_NODE_TYPES.TemplateLiteral) {
    return node.quasis.map((quasi) => quasi.value.cooked ?? '').join('*');
  }
  return getStaticString(node);
}

/**
 * @param {Node | undefined} node
 */
function isImportMetaUrl(node) {
  return (
    node?.type === AST_NODE_TYPES.MemberExpression &&
    node.object.type === AST_NODE_TYPES.MetaProperty &&
    node.object.meta.name === 'import' &&
    !node.computed &&
    node.property.name === 'url'
  );
}

/**
 * @param {Node} node
 */
function isInJSXClosingElement(node) {
  let current = node.parent;
  while (current?.type === AST_NODE_TYPES.JSXMemberExpression) {
    current = current.parent;
  }
  return current?.type === AST_NODE_TYPES.JSXClosingElement;
}

/**
 * @param {ObjectPattern} pattern
 * @returns {NamespaceMember[]}
 */
function getDestructuredMembers(pattern) {
  return pattern.properties.flatMap((property) => {
    if (property.type !== AST_NODE_TYPES.Property) {
      return [];
    }
    const name =
      !property.computed && property.key.type === AST_NODE_TYPES.Identifier
        ? property.key.name
        : getStaticString(property.key);
    return [{ node: property, name }];
  });
}

/**
 * @param {Node} identifier
 * @returns {NamespaceMember[]}
 */
function getNamespaceMembers(identifier) {
  const parent = identifier.parent;
  switch (parent?.type) {
    case AST_NODE_TYPES.MemberExpression:
      if (parent.object !== identifier) {
        return [];
      }
      return [{ node: parent, name: parent.computed ? getStaticString(parent.property) : parent.property.name }];
    case AST_NODE_TYPES.JSXMemberExpression:
      if (parent.object !== identifier || isInJSXClosingElement(parent)) {
        return [];
      }
      return [{ node: parent, name: parent.property.name }];
    case AST_NODE_TYPES.TSQualifiedName:
      return parent.left === identifier ? [{ node: parent, name: parent.right.name }] : [];
    case AST_NODE_TYPES.VariableDeclarator:
      return parent.init === identifier && parent.id.type === AST_NODE_TYPES.ObjectPattern
        ? getDestructuredMembers(parent.id)
        : [];
    case AST_NODE_TYPES.AssignmentExpression:
      return parent.right === identifier && parent.left.type === AST_NODE_TYPES.ObjectPattern
        ? getDestructuredMembers(parent.left)
        : [];
    default:
      return [];
  }
}

const noMonacoRule = createRule({
  create(context) {
    /**
     * @param {Node} node
     * @param {string | undefined} source
     */
    function checkModule(node, source) {
      if (source === undefined || !isMonacoModule(source)) {
        return false;
      }
      context.report({ node, messageId: 'monacoModule', data: { source } });
      return true;
    }

    /**
     * @param {Node} node
     * @param {string | undefined} name
     * @param {string} source
     * @param {Set<string>} restrictedNames
     */
    function checkExport(node, name, source, restrictedNames) {
      if (name !== undefined && restrictedNames.has(name)) {
        context.report({ node, messageId: 'monacoExport', data: { name, source } });
      }
    }

    /**
     * @param {ImportDeclaration | ExportNamedDeclaration} node
     */
    function checkDeclaration(node) {
      const source = node.source?.value;
      if (source === undefined || checkModule(node, source)) {
        return;
      }

      const restrictedNames = monacoExportsBySource.get(source);
      if (!restrictedNames) {
        return;
      }

      for (const specifier of node.specifiers) {
        if (specifier.type === AST_NODE_TYPES.ImportSpecifier) {
          checkExport(specifier, getName(specifier.imported), source, restrictedNames);
        } else if (specifier.type === AST_NODE_TYPES.ExportSpecifier) {
          checkExport(specifier, getName(specifier.local), source, restrictedNames);
        } else if (specifier.type === AST_NODE_TYPES.ImportNamespaceSpecifier) {
          for (const variable of context.sourceCode.getDeclaredVariables(specifier)) {
            for (const reference of variable.references) {
              for (const member of getNamespaceMembers(reference.identifier)) {
                checkExport(member.node, member.name, source, restrictedNames);
              }
            }
          }
        }
      }
    }

    return {
      ImportDeclaration: checkDeclaration,
      ExportNamedDeclaration: checkDeclaration,
      ExportAllDeclaration(node) {
        checkModule(node, node.source.value);
      },
      ImportExpression(node) {
        checkModule(node, getModuleSource(node.source));
      },
      TSImportType(node) {
        checkModule(node, node.source.value);
      },
      TSExternalModuleReference(node) {
        checkModule(node, node.expression.value);
      },
      TSModuleDeclaration(node) {
        if (node.id.type === AST_NODE_TYPES.Literal) {
          checkModule(node.id, node.id.value);
        }
      },
      CallExpression(node) {
        if (node.callee.type === AST_NODE_TYPES.Identifier && node.callee.name === 'require') {
          checkModule(node, getModuleSource(node.arguments[0]));
        }
      },
      NewExpression(node) {
        if (
          node.callee.type === AST_NODE_TYPES.Identifier &&
          node.callee.name === 'URL' &&
          isImportMetaUrl(node.arguments[1])
        ) {
          checkModule(node, getModuleSource(node.arguments[0]));
        }
      },
    };
  },
  name: 'no-monaco',
  meta: {
    type: 'problem',
    docs: {
      description: 'Disallow new first-party Monaco usage',
    },
    messages: {
      monacoModule: `Monaco is being phased out of Grafana, so '{{source}}' can't be used here. ${replacement}`,
      monacoExport: `'{{name}}' from '{{source}}' is built on Monaco, which is being phased out of Grafana. ${replacement}`,
    },
    schema: [],
  },
  defaultOptions: [],
});

module.exports = noMonacoRule;
