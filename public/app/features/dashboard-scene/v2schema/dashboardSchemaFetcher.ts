import { getBackendSrv } from '@grafana/runtime';
import { dashboardAPIVersionResolver } from 'app/features/dashboard/api/DashboardAPIVersionResolver';
import { getK8sV2DashboardApiConfig } from 'app/features/dashboard/api/v2';

interface OpenAPISchema {
  components?: {
    schemas?: Record<string, JSONSchema>;
  };
}

interface JSONSchema {
  type?: string | string[];
  properties?: Record<string, JSONSchema>;
  items?: JSONSchema;
  $ref?: string;
  allOf?: JSONSchema[];
  oneOf?: JSONSchema[];
  anyOf?: JSONSchema[];
  additionalProperties?: boolean | JSONSchema;
  required?: string[];
  enum?: string[];
  const?: string;
  default?: unknown;
  description?: string;
  [key: string]: unknown;
}

function getOpenAPIEndpoint(group: string, version: string): string {
  return `/openapi/v3/apis/${group}/${version}`;
}

function getDashboardSchemaKey(version: string): string {
  return `com.github.grafana.grafana.apps.dashboard.pkg.apis.dashboard.${version}.Dashboard`;
}

let cachedSchema: JSONSchema | null = null;
let fetchPromise: Promise<JSONSchema> | null = null;

export async function fetchDashboardSchema(): Promise<JSONSchema> {
  if (cachedSchema) {
    return cachedSchema;
  }
  if (fetchPromise) {
    return fetchPromise;
  }
  fetchPromise = doFetchSchema();
  try {
    cachedSchema = await fetchPromise;
    return cachedSchema;
  } finally {
    fetchPromise = null;
  }
}

async function doFetchSchema(): Promise<JSONSchema> {
  await dashboardAPIVersionResolver.resolve();
  const { group, version } = getK8sV2DashboardApiConfig();
  const endpoint = getOpenAPIEndpoint(group, version);
  const schemaKey = getDashboardSchemaKey(version);

  const openApiSchema = await getBackendSrv().get<OpenAPISchema>(endpoint);

  if (!openApiSchema.components?.schemas) {
    throw new Error('OpenAPI schema does not contain component schemas');
  }

  const schemas = openApiSchema.components.schemas;
  const theSchema = schemas[schemaKey];
  if (!theSchema) {
    throw new Error(`Dashboard schema not found: ${schemaKey}`);
  }
  if (theSchema.required) {
    theSchema.required = theSchema.required.filter((prop) => prop !== 'status'); // ignore status
  }

  const definitions: Record<string, JSONSchema> = {};
  for (const [key, schema] of Object.entries(schemas)) {
    definitions[convertRefToDefinitionKey(key)] = flattenSingleRefAllOf(schema);
  }

  const jsonSchema: JSONSchema = {
    $schema: 'http://json-schema.org/draft-07/schema#',
    ...flattenSingleRefAllOf(theSchema),
    definitions,
  };

  replaceRefs(jsonSchema);
  fixOpenAPIMismatches(definitions);

  return jsonSchema;
}

// --- OpenAPI to JSON Schema helpers ---

/** OpenAPI often wraps $ref in a single-element allOf; flatten it. */
function flattenSingleRefAllOf(schema: JSONSchema): JSONSchema {
  const result: JSONSchema = { ...schema };
  if (result.allOf?.length === 1 && result.allOf[0].$ref) {
    result.$ref = result.allOf[0].$ref;
    delete result.allOf;
  }
  return result;
}

function convertRefToDefinitionKey(key: string): string {
  return key.replace(/\./g, '_');
}

// --- Post-processing: fix OpenAPI generator mismatches ---
//
// The k8s OpenAPI generator doesn't account for Go's custom JSON marshalers,
// so several schema patterns need correction:
// - kind fields are emitted as plain strings instead of const values
// - scalar union types are emitted as structs instead of oneOf
// - map[string]interface{} values are constrained to objects instead of any
// - nullable numbers are emitted as required plain numbers
// - discriminated unions are emitted as struct properties instead of if/then

function fixOpenAPIMismatches(definitions: Record<string, JSONSchema>): void {
  fixKindConstraints(definitions);
  fixScalarUnions(definitions);
  fixOpaqueMaps(definitions);
  fixAnyValueProperties(definitions);
  fixNullableNumbers(definitions);
  fixDiscriminatedUnions(definitions);
}

// Kind values that are dynamic (e.g. plugin ID), not fixed strings.
const DYNAMIC_KIND_DEFINITIONS = new Set(['TransformationKind']);

/**
 * Injects `const` on `kind` properties. The Go generator emits `type: string`,
 * but `Dashboard<Name>Kind` types always have a fixed kind value derived from the type name.
 */
function fixKindConstraints(definitions: Record<string, JSONSchema>): void {
  for (const [key, schema] of Object.entries(definitions)) {
    const kindProp = schema.properties?.kind;
    if (!kindProp || kindProp.type !== 'string') {
      continue;
    }

    const match = key.match(/_Dashboard(\w+Kind)$/);
    if (match) {
      if (!DYNAMIC_KIND_DEFINITIONS.has(match[1])) {
        kindProp.const = match[1].replace(/Kind$/, '');
      }
      continue;
    }

    if (key.endsWith('_DashboardElementReference')) {
      kindProp.const = 'ElementReference';
    }
  }
}

// Scalar union types: custom marshalers serialize as plain values,
// but the generator emits struct-based schemas.
const SCALAR_UNION_REPLACEMENTS: Record<string, JSONSchema> = {
  DashboardStringOrArrayOfString: {
    oneOf: [{ type: 'string' }, { type: 'array', items: { type: 'string' } }],
  },
  DashboardStringOrFloat64: {
    oneOf: [{ type: 'string' }, { type: 'number' }],
  },
};

function fixScalarUnions(definitions: Record<string, JSONSchema>): void {
  for (const [key, schema] of Object.entries(definitions)) {
    for (const [suffix, replacement] of Object.entries(SCALAR_UNION_REPLACEMENTS)) {
      if (key.endsWith(`_${suffix}`)) {
        delete schema.type;
        delete schema.properties;
        delete schema.required;
        Object.assign(schema, replacement);
        break;
      }
    }
  }
}

// map[string]interface{} properties: the generator maps interface{} to { type: object },
// incorrectly rejecting primitives as map values.
const OPAQUE_MAP_PROPERTIES: Record<string, string[]> = {
  DashboardFieldConfig: ['custom'],
  DashboardVizConfigSpec: ['options'],
  DashboardDataQueryKind: ['spec'],
  DashboardAnnotationQuerySpec: ['legacyOptions'],
};

function fixOpaqueMaps(definitions: Record<string, JSONSchema>): void {
  for (const [key, schema] of Object.entries(definitions)) {
    for (const [suffix, props] of Object.entries(OPAQUE_MAP_PROPERTIES)) {
      if (key.endsWith(`_${suffix}`)) {
        for (const p of props) {
          if (schema.properties?.[p]) {
            schema.properties[p] = { type: 'object', additionalProperties: true };
          }
        }
      }
    }
  }
}

// interface{} properties that accept any JSON type (string, number, boolean, array, object, null).
// The generator emits { type: "object" } which incorrectly rejects non-object values.
// Unlike opaque maps (which are always objects with arbitrary keys), these can be any type.
const ANY_VALUE_PROPERTIES: Record<string, string[]> = {
  DashboardDynamicConfigValue: ['value'],
  DashboardMatcherConfig: ['options'],
  DashboardDataTransformerConfig: ['options'],
};

function fixAnyValueProperties(definitions: Record<string, JSONSchema>): void {
  for (const [key, schema] of Object.entries(definitions)) {
    for (const [suffix, props] of Object.entries(ANY_VALUE_PROPERTIES)) {
      if (key.endsWith(`_${suffix}`)) {
        for (const p of props) {
          if (schema.properties?.[p]) {
            // Remove type constraint entirely — accept any JSON value
            schema.properties[p] = {};
          }
        }
      }
    }
  }
}

// `float64 | null` fields where null means an open-ended bound (-Infinity or +Infinity). The
// generator emits them as required numbers, so null fails validation. The scene serializer also
// drops null values before saving, and the API reads a missing value as null, so they must be
// optional too. Otherwise any dashboard with a base threshold or an open-ended range mapping
// can't be saved from the editor.
const NULLABLE_NUMBER_PROPERTIES: Array<{ key: RegExp; props: string[] }> = [
  { key: /_DashboardThreshold$/, props: ['value'] },
  // The generator prefixes this one with the API version, e.g. DashboardV2beta1RangeMapOptions.
  { key: /_DashboardV\w+RangeMapOptions$/, props: ['from', 'to'] },
];

function fixNullableNumbers(definitions: Record<string, JSONSchema>): void {
  for (const [key, schema] of Object.entries(definitions)) {
    for (const { key: pattern, props } of NULLABLE_NUMBER_PROPERTIES) {
      if (!pattern.test(key)) {
        continue;
      }
      for (const p of props) {
        if (schema.properties?.[p]) {
          schema.properties[p] = { ...schema.properties[p], type: ['number', 'null'] };
        }
      }
      if (schema.required) {
        schema.required = schema.required.filter((prop) => !props.includes(prop));
      }
    }
  }
}

// Unions that use a field other than `kind` as discriminator.
// kind-discriminated unions are auto-detected via "KindOr" in the definition key.
const TYPE_DISCRIMINATED_UNIONS: Record<
  string,
  { discriminator: string; variants: Array<{ value: string; refSuffix: string }> }
> = {
  DashboardValueMapOrRangeMapOrRegexMapOrSpecialValueMap: {
    discriminator: 'type',
    variants: [
      { value: 'value', refSuffix: 'DashboardValueMap' },
      { value: 'range', refSuffix: 'DashboardRangeMap' },
      { value: 'regex', refSuffix: 'DashboardRegexMap' },
      { value: 'special', refSuffix: 'DashboardSpecialValueMap' },
    ],
  },
};

/**
 * Converts discriminated union definitions from struct-based properties to
 * `allOf` schemas with `if/then` conditions. Handles two patterns:
 * - kind-discriminated: auto-detected via "KindOr" in the definition key
 * - type-discriminated: configured in TYPE_DISCRIMINATED_UNIONS
 */
function fixDiscriminatedUnions(definitions: Record<string, JSONSchema>): void {
  for (const [key, schema] of Object.entries(definitions)) {
    // Auto-detect kind-discriminated unions
    if (key.includes('KindOr')) {
      const variants = schema.oneOf
        ? collectTaggedVariants(schema.oneOf)
        : collectKindVariants(schema.properties ?? {});
      if (variants.length > 0) {
        delete schema.oneOf;
        applyDiscriminatedUnion(schema, 'kind', variants, ['kind', 'spec']);
        continue;
      }
    }

    // Manually configured type-discriminated unions
    for (const [suffix, config] of Object.entries(TYPE_DISCRIMINATED_UNIONS)) {
      if (!key.endsWith(`_${suffix}`)) {
        continue;
      }
      const prefix = key.replace(suffix, '');
      const variants = config.variants
        .filter((v) => definitions[`${prefix}${v.refSuffix}`])
        .map((v) => ({ value: v.value, ref: `#/definitions/${prefix}${v.refSuffix}` }));
      if (variants.length > 0) {
        applyDiscriminatedUnion(schema, config.discriminator, variants);
      }
      break;
    }
  }
}

// Use if/then for tagged OpenAPI unions so CodeMirror reports the invalid
// field within the selected variant instead of an error on the entire union.
function collectTaggedVariants(branches: JSONSchema[]): Array<{ value: string; ref: string }> {
  const variants: Array<{ value: string; ref: string }> = [];
  for (const { allOf } of branches) {
    const ref = allOf?.[0]?.$ref;
    const kinds = allOf?.[1]?.properties?.kind?.enum;
    if (!ref || allOf?.length !== 2 || kinds?.length !== 1) {
      return [];
    }
    variants.push({ value: kinds[0], ref });
  }
  return variants;
}

/** Extracts variant refs and kind values from a kind-discriminated union's properties. */
function collectKindVariants(properties: Record<string, JSONSchema>): Array<{ value: string; ref: string }> {
  const variants: Array<{ value: string; ref: string }> = [];
  for (const propSchema of Object.values(properties)) {
    if (!propSchema.$ref) {
      return []; // All properties must be $ref for this to be a union
    }
    const match = propSchema.$ref.replace('#/definitions/', '').match(/_Dashboard(\w+)Kind$/);
    if (match) {
      variants.push({ value: match[1], ref: propSchema.$ref });
    }
  }
  return variants;
}

/** Replaces a schema in-place with an allOf + if/then discriminated union. */
function applyDiscriminatedUnion(
  schema: JSONSchema,
  discriminator: string,
  variants: Array<{ value: string; ref: string }>,
  requiredFields?: string[]
): void {
  delete schema.type;
  delete schema.properties;
  delete schema.required;

  schema.type = 'object';
  schema.required = requiredFields ?? [discriminator];
  schema.properties = {
    [discriminator]: { type: 'string', enum: variants.map((v) => v.value) },
  };
  schema.allOf = variants.map((v) => ({
    if: { properties: { [discriminator]: { const: v.value } } },
    then: { $ref: v.ref },
  }));
}

// --- $ref path rewriting ---

function isRecord(obj: unknown): obj is Record<string, unknown> {
  return typeof obj === 'object' && obj !== null && !Array.isArray(obj);
}

function replaceRefs(obj: unknown): void {
  if (!obj || typeof obj !== 'object') {
    return;
  }
  if (Array.isArray(obj)) {
    for (const item of obj) {
      replaceRefs(item);
    }
    return;
  }
  if (!isRecord(obj)) {
    return;
  }
  if (typeof obj.$ref === 'string' && obj.$ref.startsWith('#/components/schemas/')) {
    obj.$ref = `#/definitions/${convertRefToDefinitionKey(obj.$ref.replace('#/components/schemas/', ''))}`;
  }
  for (const value of Object.values(obj)) {
    replaceRefs(value);
  }
}
