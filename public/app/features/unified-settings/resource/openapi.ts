/* Issue messages are diagnostics for developers (console, tests), not user interface text. */
/* eslint-disable @grafana/i18n/no-untranslated-strings */
import { type SettingsIssue } from '../schema';
import { getOwn, isObject, setOwn } from '../schema/paths';
import { type SettingsJsonSchema, type SettingsResourceRef } from '../types';

export interface GroupVersionKind {
  group: string;
  version: string;
  kind: string;
}

export interface KindSchema {
  gvk: GroupVersionKind;
  /** `spec` of the kind with every `$ref` and `allOf` resolved; undefined when the kind has none */
  spec?: SettingsJsonSchema;
  issues: SettingsIssue[];
}

const REF_PREFIX = '#/components/schemas/';
const MAX_DEPTH = 32;
/** Shared definitions are inlined once per use, so a document reusing them a lot could blow up without a cap */
const MAX_NODES = 20000;
/** Resources have no plugin resources endpoint to call and no secure values to store */
const UNSUPPORTED_ANNOTATIONS = ['x-grafana-action'];

export function openApiUrl(ref: SettingsResourceRef): string {
  return `/openapi/v3/apis/${encodeURIComponent(ref.group)}/${encodeURIComponent(ref.version)}`;
}

function schemasOf(doc: unknown): Record<string, unknown> {
  const components = isObject(doc) ? doc.components : undefined;
  return isObject(components) && isObject(components.schemas) ? components.schemas : {};
}

function gvksOf(schema: unknown): GroupVersionKind[] {
  const raw = isObject(schema) ? schema['x-kubernetes-group-version-kind'] : undefined;
  if (!Array.isArray(raw)) {
    return [];
  }
  return raw.filter(
    (entry): entry is GroupVersionKind =>
      isObject(entry) &&
      typeof entry.group === 'string' &&
      typeof entry.version === 'string' &&
      typeof entry.kind === 'string'
  );
}

function refName(ref: unknown): string | undefined {
  return typeof ref === 'string' && ref.startsWith(REF_PREFIX) ? ref.slice(REF_PREFIX.length) : undefined;
}

/** The schema the GET of one object answers with: exact, since it is what the server serves for the resource */
function nameFromPaths(doc: unknown, ref: SettingsResourceRef): string | undefined {
  const paths = isObject(doc) && isObject(doc.paths) ? doc.paths : {};
  const base = `/apis/${ref.group}/${ref.version}`;
  const path = ref.namespaced
    ? `${base}/namespaces/{namespace}/${ref.resource}/{name}`
    : `${base}/${ref.resource}/{name}`;
  const item = getOwn(paths, path);
  const get = isObject(item) ? item.get : undefined;
  const responses = isObject(get) ? get.responses : undefined;
  const ok = isObject(responses) ? getOwn(responses, '200') : undefined;
  const content = isObject(ok) ? ok.content : undefined;
  const json = isObject(content) ? getOwn(content, 'application/json') : undefined;
  return refName(isObject(json) && isObject(json.schema) ? json.schema.$ref : undefined);
}

function pluralOf(kind: string): string[] {
  const lower = kind.toLowerCase();
  return [lower, `${lower}s`, `${lower}es`, lower.endsWith('y') ? `${lower.slice(0, -1)}ies` : lower];
}

/** Without the path (a trimmed document), the kind is the one of the group version whose plural is the resource */
function nameFromGvk(doc: unknown, ref: SettingsResourceRef): string | undefined {
  const candidates = Object.entries(schemasOf(doc)).filter(([, schema]) =>
    gvksOf(schema).some(
      (gvk) => gvk.group === ref.group && gvk.version === ref.version && pluralOf(gvk.kind).includes(ref.resource)
    )
  );
  return candidates.length === 1 ? candidates[0][0] : undefined;
}

interface ResolveContext {
  schemas: Record<string, unknown>;
  issues: SettingsIssue[];
  nodes: number;
}

function mergeInto(target: Record<string, unknown>, source: Record<string, unknown>): void {
  for (const [key, value] of Object.entries(source)) {
    const existing = getOwn(target, key);
    if (key === 'properties' && isObject(existing) && isObject(value)) {
      setOwn(target, key, { ...value, ...existing });
    } else if (key === 'required' && Array.isArray(existing) && Array.isArray(value)) {
      setOwn(target, key, [...new Set([...existing, ...value])]);
    } else if (!Object.hasOwn(target, key)) {
      setOwn(target, key, value);
    }
  }
}

/**
 * Inlines `$ref` (local component references only) and folds `allOf` into its parent, which is how the Kubernetes
 * OpenAPI wraps every reference. Cycles and anything deeper than MAX_DEPTH become an empty schema, which the
 * parser then skips with an issue, so a hostile or recursive document cannot hang or crash the page.
 */
function resolve(node: unknown, at: string, stack: string[], depth: number, ctx: ResolveContext): unknown {
  if (!isObject(node)) {
    return Array.isArray(node) ? node.map((entry) => resolve(entry, at, stack, depth, ctx)) : node;
  }
  ctx.nodes++;
  if (depth > MAX_DEPTH || ctx.nodes > MAX_NODES) {
    ctx.issues.push({ path: at, message: 'Schema nested too deeply or too large; skipped' });
    return {};
  }

  const { $ref, allOf, ...rest } = node;
  const result: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(rest)) {
    if (UNSUPPORTED_ANNOTATIONS.includes(key)) {
      ctx.issues.push({ path: at, message: `${key} is not supported for resources; ignored` });
      continue;
    }
    if (key === 'properties' && isObject(value)) {
      const properties: Record<string, unknown> = {};
      for (const [name, child] of Object.entries(value)) {
        setOwn(properties, name, resolve(child, at ? `${at}.${name}` : name, stack, depth + 1, ctx));
      }
      setOwn(result, key, properties);
    } else if (['items', 'additionalProperties', 'oneOf', 'anyOf', 'not'].includes(key)) {
      setOwn(result, key, resolve(value, at, stack, depth + 1, ctx));
    } else {
      setOwn(result, key, value);
    }
  }

  if ($ref !== undefined) {
    const name = refName($ref);
    const target = name !== undefined ? getOwn(ctx.schemas, name) : undefined;
    if (name === undefined || target === undefined) {
      ctx.issues.push({ path: at, message: `Unresolvable $ref ${JSON.stringify($ref)}; skipped` });
      return {};
    }
    if (stack.includes(name)) {
      ctx.issues.push({ path: at, message: `Recursive $ref ${name}; skipped` });
      return {};
    }
    const resolved = resolve(target, at, [...stack, name], depth + 1, ctx);
    if (isObject(resolved)) {
      mergeInto(result, resolved);
    }
  }
  if (Array.isArray(allOf)) {
    for (const member of allOf) {
      const resolved = resolve(member, at, stack, depth + 1, ctx);
      if (isObject(resolved)) {
        mergeInto(result, resolved);
      }
    }
  }
  return result;
}

/**
 * Finds the kind behind a resource in the group version's OpenAPI v3 document and returns its `spec`, resolved.
 * Undefined when the document does not describe the resource.
 */
export function findKindSchema(doc: unknown, ref: SettingsResourceRef): KindSchema | undefined {
  const schemas = schemasOf(doc);
  const name = nameFromPaths(doc, ref) ?? nameFromGvk(doc, ref);
  const schema = name !== undefined ? getOwn(schemas, name) : undefined;
  if (name === undefined || !isObject(schema)) {
    return undefined;
  }
  const gvk = gvksOf(schema).find((candidate) => candidate.group === ref.group && candidate.version === ref.version);
  const ctx: ResolveContext = { schemas, issues: [], nodes: 0 };
  const properties = isObject(schema.properties) ? schema.properties : {};
  const spec = properties.spec === undefined ? undefined : resolve(properties.spec, '', [name], 0, ctx);
  return {
    gvk: gvk ?? { group: ref.group, version: ref.version, kind: name.split('.').pop() ?? name },
    spec: isObject(spec) ? spec : undefined,
    issues: ctx.issues,
  };
}
