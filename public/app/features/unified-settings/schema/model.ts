/* Issue messages are diagnostics for plugin authors (console, tests), not user interface text. */
/* eslint-disable @grafana/i18n/no-untranslated-strings */
import { isSafeIconName } from '../safe';
import { SETTINGS_GROUPS, type SettingsPlacement, type SettingsSchemaItem } from '../types';

import { findUnsupportedKeyword, type SettingsWhen } from './conditions';
import { createRecord, getOwn, isObject, setOwn } from './paths';

const MAX_NESTING = 32;
const MAX_FIELDS = 500;
const MAX_TITLE_LENGTH = 200;
const MAX_DESCRIPTION_LENGTH = 2000;
const MAX_DEFAULT_ENTRIES = 200;
const MAX_ACTION_PATH_LENGTH = 512;

export type FieldKind =
  | 'text'
  | 'textarea'
  | 'code'
  | 'secret'
  | 'radio'
  | 'select'
  | 'switch'
  | 'slider'
  | 'duration'
  | 'number'
  | 'kv-list'
  | 'datasource-picker'
  | 'status'
  | 'multi-select'
  /** Rendered by an exposed plugin component (`x-grafana-escape`) */
  | 'escape';

export type FieldValueType = 'string' | 'number' | 'integer' | 'boolean' | 'array' | 'object';

export type SettingsFormat = 'uri' | 'email' | 'duration';

export interface SettingsOption {
  value: string | number;
  label: string;
  description?: string;
}

export interface SettingsConstraints {
  minimum?: number;
  maximum?: number;
  minLength?: number;
  maxLength?: number;
  pattern?: string;
  format?: SettingsFormat;
}

export interface SettingsAction {
  id: string;
  label: string;
  kind: 'test';
  request: { method: 'GET' | 'POST'; path: string };
  resultTo?: 'status';
}

export interface SettingsField {
  /** Dotted path inside `jsonData` (`openAI.apiPath`). Also the deep-link anchor (`#key`). */
  key: string;
  path: string[];
  kind: FieldKind;
  valueType: FieldValueType;
  title: string;
  description?: string;
  placeholder?: string;
  default?: unknown;
  required: boolean;
  /**
   * Key of the nearest optional ancestor object. The field is only required once something inside that object
   * is set, because an absent optional object has nothing to validate.
   */
  optionalAncestor?: string;
  constraints: SettingsConstraints;
  /** Closed choices from `oneOf`/`enum` (for arrays: from `items`) */
  options?: SettingsOption[];
  /** Arrays of strings without `items.enum` accept free values */
  allowCustomValues?: boolean;
  /** `writeOnly` and listed in `secureValues`: stored in secureJsonData, never read back */
  secret: boolean;
  readOnly: boolean;
  managed?: 'cloud' | 'cloud-optional';
  requires?: string;
  reload: boolean;
  keywords: string[];
  when?: SettingsWhen;
  action?: SettingsAction;
  escape?: { component: string };
  datasourceType?: string;
  sectionId: string;
  order?: number;
}

export interface SettingsSection {
  id: string;
  /** Empty for the implicit section that holds fields without `x-grafana-section` */
  title: string;
  description?: string;
  collapsed: boolean;
  fields: SettingsField[];
}

export interface SettingsIssue {
  /** Dotted field key, or an annotation location such as `x-grafana-sections` */
  path: string;
  message: string;
}

export interface SettingsModel {
  pluginId: string;
  title?: string;
  description?: string;
  placement: SettingsPlacement;
  sections: SettingsSection[];
  /** Every rendered field, in display order */
  fields: SettingsField[];
  fieldsByKey: Record<string, SettingsField>;
  /** `x-grafana-save.postSaveCheck`: id of a field action to run after a successful save */
  postSaveCheck?: SettingsAction;
  issues: SettingsIssue[];
}

export const DEFAULT_SECTION_ID = '_default';

const ROOT_ANNOTATIONS = ['x-grafana-settings', 'x-grafana-sections', 'x-grafana-save'];

const FIELD_ANNOTATIONS = [
  'x-grafana-section',
  'x-grafana-order',
  'x-grafana-widget',
  'x-grafana-when',
  'x-grafana-managed',
  'x-grafana-requires',
  'x-grafana-reload',
  'x-grafana-keywords',
  'x-grafana-datasource-type',
  'x-grafana-action',
  'x-grafana-escape',
  'x-grafana-scope',
];

const VALUE_TYPES: FieldValueType[] = ['string', 'number', 'integer', 'boolean', 'array', 'object'];
const FORMATS: SettingsFormat[] = ['uri', 'email', 'duration'];
const WIDGETS: FieldKind[] = [
  'text',
  'textarea',
  'code',
  'secret',
  'radio',
  'select',
  'switch',
  'slider',
  'duration',
  'number',
  'kv-list',
  'datasource-picker',
  'status',
];

const WIDGETS_BY_TYPE: Record<FieldValueType, FieldKind[]> = {
  string: ['text', 'textarea', 'code', 'select', 'radio', 'duration', 'datasource-picker', 'status'],
  number: ['number', 'slider', 'select', 'radio', 'status'],
  integer: ['number', 'slider', 'select', 'radio', 'status'],
  boolean: ['switch', 'status'],
  array: ['multi-select'],
  object: ['kv-list'],
};

interface ParseContext {
  secureValues: Map<string, { description?: string; required: boolean }>;
  /** The field limit was hit and reported */
  capped: boolean;
  consumedSecureKeys: string[];
  sectionIds: string[];
  issues: SettingsIssue[];
  fields: Array<{ field: SettingsField; index: number }>;
}

interface ParentInfo {
  path: string[];
  required: string[];
  optionalAncestor?: string;
  sectionId?: string;
  order?: number;
  when?: SettingsWhen;
}

function humanize(name: string): string {
  const spaced = name
    .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
    .replace(/[_-]+/g, ' ')
    .trim()
    .toLowerCase();
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

function asString(value: unknown): string | undefined {
  return typeof value === 'string' && value.trim() !== '' ? value : undefined;
}

/** Titles and descriptions are plugin text rendered in the page: very long ones are cut and reported */
function asText(value: unknown, max: number, path: string, issues: SettingsIssue[]): string | undefined {
  const text = asString(value);
  if (text !== undefined && text.length > max) {
    issues.push({ path, message: `Text longer than ${max} characters; shortened` });
    return text.slice(0, max);
  }
  return text;
}

/** Defaults are small flat values; anything bigger is a schema bug and would be cloned on every render */
function isReasonableDefault(type: FieldValueType, value: unknown): boolean {
  if (Array.isArray(value)) {
    return value.length <= MAX_DEFAULT_ENTRIES && value.every((v) => typeof v === 'string' || typeof v === 'number');
  }
  if (isObject(value)) {
    const values = Object.values(value);
    return type === 'object' && values.length <= MAX_DEFAULT_ENTRIES && values.every((v) => typeof v === 'string');
  }
  return true;
}

function asFiniteNumber(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined;
}

function matchesValueType(type: FieldValueType, value: unknown): boolean {
  switch (type) {
    case 'string':
      return typeof value === 'string';
    case 'number':
      return typeof value === 'number';
    case 'integer':
      return typeof value === 'number' && Number.isInteger(value);
    case 'boolean':
      return typeof value === 'boolean';
    case 'array':
      return Array.isArray(value);
    case 'object':
      return isObject(value);
  }
}

function parseOptions(
  node: Record<string, unknown>,
  path: string,
  issues: SettingsIssue[]
): SettingsOption[] | undefined {
  const options: SettingsOption[] = [];
  if (Array.isArray(node.oneOf)) {
    for (const entry of node.oneOf) {
      const value = isObject(entry) ? entry.const : undefined;
      if (!isObject(entry) || (typeof value !== 'string' && typeof value !== 'number')) {
        issues.push({ path, message: 'oneOf entries must be {const: string | number, title}; entry skipped' });
        continue;
      }
      options.push({
        value,
        label: asText(entry.title, MAX_TITLE_LENGTH, path, issues) ?? String(value).slice(0, MAX_TITLE_LENGTH),
        description: asText(entry.description, MAX_DESCRIPTION_LENGTH, path, issues),
      });
    }
  } else if (Array.isArray(node.enum)) {
    for (const value of node.enum) {
      if (typeof value !== 'string' && typeof value !== 'number') {
        issues.push({ path, message: 'enum values must be strings or numbers; value skipped' });
        continue;
      }
      options.push({ value, label: String(value) });
    }
  }
  return options.length > 0 ? options : undefined;
}

/**
 * A resource path is called with the admin's session, so it may not climb out of the plugin's resources (also not via
 * percent-encoded dot segments, which is why `%` is not allowed at all) and carries no query or fragment.
 */
export function isSafeResourcePath(path: string): boolean {
  return (
    path.length <= MAX_ACTION_PATH_LENGTH &&
    /^\/[A-Za-z0-9._~!$&'()*+,=:@/-]*$/.test(path) &&
    !path.startsWith('//') &&
    !path.split('/').some((segment) => segment === '.' || segment === '..')
  );
}

function parseAction(raw: unknown, path: string, issues: SettingsIssue[]): SettingsAction | undefined {
  const request = isObject(raw) ? raw.request : undefined;
  if (
    !isObject(raw) ||
    !asString(raw.id) ||
    !asString(raw.label) ||
    raw.kind !== 'test' ||
    !isObject(request) ||
    (request.method !== 'GET' && request.method !== 'POST') ||
    typeof request.path !== 'string' ||
    !isSafeResourcePath(request.path)
  ) {
    issues.push({
      path,
      message:
        "x-grafana-action must be {id, label, kind: 'test', request: {method: GET|POST, path: '/…'}} with a plain path; ignored",
    });
    return undefined;
  }
  if (raw.resultTo !== undefined && raw.resultTo !== 'status') {
    issues.push({ path, message: "x-grafana-action.resultTo only supports 'status'; ignored" });
  }
  return {
    id: String(raw.id),
    label: String(raw.label),
    kind: 'test',
    request: { method: request.method, path: request.path },
    resultTo: raw.resultTo === 'status' ? 'status' : undefined,
  };
}

function lintAnnotations(node: Record<string, unknown>, allowed: string[], path: string, issues: SettingsIssue[]) {
  for (const key of Object.keys(node)) {
    if (key.startsWith('x-grafana-') && !allowed.includes(key)) {
      issues.push({ path, message: `Unknown or misplaced annotation ${key} ignored` });
    }
  }
}

function resolveKind(
  valueType: FieldValueType,
  node: Record<string, unknown>,
  options: SettingsOption[] | undefined,
  constraints: SettingsConstraints,
  path: string,
  issues: SettingsIssue[]
): FieldKind {
  const fallback = (): FieldKind => {
    switch (valueType) {
      case 'array':
        return 'multi-select';
      case 'object':
        return 'kv-list';
      case 'boolean':
        return 'switch';
      case 'number':
      case 'integer':
        return options ? 'select' : 'number';
      case 'string':
        if (options) {
          return 'select';
        }
        if (constraints.format === 'duration') {
          return 'duration';
        }
        return (constraints.maxLength ?? 0) > 200 ? 'textarea' : 'text';
    }
  };

  const requested = node['x-grafana-widget'];
  if (requested === undefined) {
    return fallback();
  }
  const widget = WIDGETS.find((candidate) => candidate === requested);
  if (!widget || !WIDGETS_BY_TYPE[valueType].includes(widget)) {
    issues.push({
      path,
      message: `Widget ${JSON.stringify(requested)} does not apply to a ${valueType}; using the default`,
    });
    return fallback();
  }
  if ((widget === 'select' || widget === 'radio') && !options) {
    issues.push({ path, message: `Widget ${widget} needs enum or oneOf; using the default` });
    return fallback();
  }
  if (widget === 'slider' && (constraints.minimum === undefined || constraints.maximum === undefined)) {
    issues.push({ path, message: 'Widget slider needs minimum and maximum; using the default' });
    return fallback();
  }
  return widget;
}

/** One bad property must not take the rest of the form with it */
function parseProperty(name: string, raw: unknown, parent: ParentInfo, ctx: ParseContext, index: number): void {
  if (ctx.capped) {
    return;
  }
  const key = [...parent.path, name].join('.');
  if (parent.path.length >= MAX_NESTING) {
    ctx.issues.push({ path: key, message: `Nested deeper than ${MAX_NESTING} levels; skipped` });
    return;
  }
  try {
    parsePropertyUnsafe(name, raw, parent, ctx, index);
  } catch (err) {
    ctx.issues.push({
      path: key,
      message: `Could not be parsed, skipped: ${err instanceof Error ? err.message : String(err)}`,
    });
  }
}

function parsePropertyUnsafe(name: string, raw: unknown, parent: ParentInfo, ctx: ParseContext, index: number): void {
  const path = [...parent.path, name];
  const key = path.join('.');
  const { issues } = ctx;

  if (!isObject(raw)) {
    issues.push({ path: key, message: 'Property schema must be an object; skipped' });
    return;
  }
  lintAnnotations(raw, FIELD_ANNOTATIONS, key, issues);

  if ('$ref' in raw) {
    issues.push({ path: key, message: '$ref is not supported; skipped' });
    return;
  }

  let valueType: FieldValueType | undefined;
  if (typeof raw.type === 'string') {
    valueType = VALUE_TYPES.find((candidate) => candidate === raw.type);
  } else if (raw.type === undefined && (raw.enum !== undefined || raw.oneOf !== undefined)) {
    const first = Array.isArray(raw.oneOf) && isObject(raw.oneOf[0]) ? raw.oneOf[0].const : undefined;
    const sample = first ?? (Array.isArray(raw.enum) ? raw.enum[0] : undefined);
    valueType = typeof sample === 'number' ? 'number' : typeof sample === 'string' ? 'string' : undefined;
  }
  if (!valueType) {
    issues.push({
      path: key,
      message: 'Needs exactly one type (string, number, integer, boolean, array, object); skipped',
    });
    return;
  }

  const sectionRaw = raw['x-grafana-section'];
  let sectionId = parent.sectionId;
  if (sectionRaw !== undefined) {
    if (typeof sectionRaw === 'string' && ctx.sectionIds.includes(sectionRaw)) {
      sectionId = sectionRaw;
    } else {
      issues.push({
        path: key,
        message: `Unknown section ${JSON.stringify(sectionRaw)}; placed in the default section`,
      });
    }
  }
  const ownOrder = asFiniteNumber(raw['x-grafana-order']);
  const order = ownOrder ?? parent.order;

  let when = parent.when;
  if (raw['x-grafana-when'] !== undefined) {
    const candidate = raw['x-grafana-when'];
    const visible = isObject(candidate) ? candidate.visible : undefined;
    const problem = isObject(candidate)
      ? visible === undefined
        ? undefined
        : findUnsupportedKeyword(visible)
      : 'x-grafana-when is not an object';
    if (problem) {
      issues.push({
        path: key,
        message: `x-grafana-when ignored (unsupported: ${problem}); the field is always visible`,
      });
    } else if (isObject(candidate) && isObject(visible)) {
      when = { visible };
    }
  }

  const required = parent.required.includes(name);
  const optionalAncestor = parent.optionalAncestor;
  const escapeRaw = raw['x-grafana-escape'];

  // Nested objects flatten into their parent's section
  if (valueType === 'object' && escapeRaw === undefined && isObject(raw.properties)) {
    const childRequired = Array.isArray(raw.required) ? raw.required.filter((r) => typeof r === 'string') : [];
    const childParent: ParentInfo = {
      path,
      required: childRequired,
      optionalAncestor: required ? optionalAncestor : key,
      sectionId,
      order,
      when,
    };
    Object.entries(raw.properties).forEach(([childName, childRaw], i) =>
      parseProperty(childName, childRaw, childParent, ctx, index * 1000 + i)
    );
    return;
  }

  const constraints: SettingsConstraints = {};
  const minimum = asFiniteNumber(raw.minimum);
  const maximum = asFiniteNumber(raw.maximum);
  if (minimum !== undefined) {
    constraints.minimum = minimum;
  }
  if (maximum !== undefined) {
    constraints.maximum = maximum;
  }
  const minLength = asFiniteNumber(raw.minLength);
  const maxLength = asFiniteNumber(raw.maxLength);
  if (minLength !== undefined && minLength >= 0) {
    constraints.minLength = minLength;
  }
  if (maxLength !== undefined && maxLength >= 0) {
    constraints.maxLength = maxLength;
  }
  if (raw.pattern !== undefined) {
    try {
      new RegExp(String(raw.pattern));
      constraints.pattern = String(raw.pattern);
    } catch {
      issues.push({ path: key, message: 'pattern is not a valid regular expression; ignored' });
    }
  }
  if (raw.format !== undefined) {
    const format = FORMATS.find((candidate) => candidate === raw.format);
    if (format) {
      constraints.format = format;
    } else {
      issues.push({ path: key, message: `format ${JSON.stringify(raw.format)} is not supported; ignored` });
    }
  }

  const secureValue = parent.path.length === 0 ? ctx.secureValues.get(name) : undefined;
  const isSecret = raw.writeOnly === true && secureValue !== undefined;
  if (raw.writeOnly === true && !isSecret) {
    issues.push({
      path: key,
      message:
        parent.path.length === 0
          ? 'writeOnly but not listed in secureValues; skipped so it is never stored as plain jsonData'
          : 'Secrets must be top-level properties; skipped',
    });
    return;
  }
  if (secureValue !== undefined && !isSecret) {
    ctx.consumedSecureKeys.push(name);
    issues.push({
      path: key,
      message: 'Listed in secureValues but not writeOnly; skipped so it is never stored as plain jsonData',
    });
    return;
  }
  if (isSecret) {
    ctx.consumedSecureKeys.push(name);
  }

  let options: SettingsOption[] | undefined;
  let allowCustomValues: boolean | undefined;
  if (valueType === 'array') {
    const items = raw.items;
    const itemType = isObject(items) ? items.type : undefined;
    if (!isObject(items) || (itemType !== 'string' && itemType !== 'number' && itemType !== 'integer')) {
      if (escapeRaw === undefined) {
        issues.push({
          path: key,
          message: 'Only arrays of strings or numbers are supported without x-grafana-escape; skipped',
        });
        return;
      }
    } else {
      options = parseOptions(items, key, issues);
      allowCustomValues = options === undefined && itemType === 'string' ? true : undefined;
      if (options === undefined && itemType !== 'string') {
        issues.push({ path: key, message: 'Arrays of numbers need items.enum or items.oneOf; skipped' });
        return;
      }
    }
  } else {
    options = parseOptions(raw, key, issues);
  }

  let kind: FieldKind;
  let escape: { component: string } | undefined;
  if (escapeRaw !== undefined) {
    const component = isObject(escapeRaw) ? asString(escapeRaw.component) : undefined;
    if (!component || !component.includes('/')) {
      issues.push({
        path: key,
        message: "x-grafana-escape must be {component: '<pluginId>/<exposedComponentId>'}; skipped",
      });
      return;
    }
    escape = { component };
    kind = 'escape';
  } else if (isSecret) {
    const widget = raw['x-grafana-widget'];
    if (widget !== undefined && widget !== 'secret') {
      issues.push({ path: key, message: 'Secrets always use the secret widget; x-grafana-widget ignored' });
    }
    if (valueType !== 'string') {
      issues.push({ path: key, message: 'Secrets must be strings; skipped' });
      return;
    }
    kind = 'secret';
  } else {
    if (raw['x-grafana-widget'] === 'secret') {
      issues.push({ path: key, message: 'Widget secret needs writeOnly and a secureValues entry; skipped' });
      return;
    }
    if (valueType === 'object') {
      const additional = raw.additionalProperties;
      if (!isObject(additional) || additional.type !== 'string') {
        issues.push({
          path: key,
          message: 'Objects need properties, additionalProperties: {type: string} or x-grafana-escape; skipped',
        });
        return;
      }
    }
    kind = resolveKind(valueType, raw, options, constraints, key, issues);
  }

  let defaultValue = raw.default;
  if (
    defaultValue !== undefined &&
    (isSecret || !matchesValueType(valueType, defaultValue) || !isReasonableDefault(valueType, defaultValue))
  ) {
    if (!isSecret) {
      issues.push({ path: key, message: `default does not match type ${valueType} or is too large; ignored` });
    }
    defaultValue = undefined;
  }

  const managedRaw = raw['x-grafana-managed'];
  const managed = managedRaw === 'cloud' || managedRaw === 'cloud-optional' ? managedRaw : undefined;
  if (managedRaw !== undefined && !managed) {
    issues.push({ path: key, message: "x-grafana-managed must be 'cloud' or 'cloud-optional'; ignored" });
  }

  const requiresRaw = raw['x-grafana-requires'];
  const requires = typeof requiresRaw === 'string' && /^[\w.:-]+$/.test(requiresRaw) ? requiresRaw : undefined;
  if (requiresRaw !== undefined && !requires) {
    issues.push({ path: key, message: 'x-grafana-requires must be an RBAC action such as plugins:write; ignored' });
  }

  const keywordsRaw = raw['x-grafana-keywords'];
  const placeholderRaw = Array.isArray(raw.examples) ? raw.examples[0] : undefined;
  const action = raw['x-grafana-action'] === undefined ? undefined : parseAction(raw['x-grafana-action'], key, issues);
  const datasourceType = asString(raw['x-grafana-datasource-type']);

  const field: SettingsField = {
    key,
    path,
    kind,
    valueType,
    title: asText(raw.title, MAX_TITLE_LENGTH, key, issues) ?? humanize(name).slice(0, MAX_TITLE_LENGTH),
    description:
      asText(raw.description, MAX_DESCRIPTION_LENGTH, key, issues) ??
      (isSecret ? asText(secureValue?.description, MAX_DESCRIPTION_LENGTH, key, issues) : undefined),
    placeholder:
      typeof placeholderRaw === 'string' || typeof placeholderRaw === 'number' ? String(placeholderRaw) : undefined,
    default: defaultValue,
    required: required || (isSecret && secureValue?.required === true),
    optionalAncestor,
    constraints,
    options,
    allowCustomValues,
    secret: isSecret,
    readOnly: raw.readOnly === true || kind === 'status',
    managed,
    requires,
    reload: raw['x-grafana-reload'] === true,
    keywords: Array.isArray(keywordsRaw) ? keywordsRaw.filter((k): k is string => typeof k === 'string') : [],
    when,
    action,
    escape,
    datasourceType,
    sectionId: sectionId ?? DEFAULT_SECTION_ID,
    order,
  };
  if (ctx.fields.length >= MAX_FIELDS) {
    if (!ctx.capped) {
      ctx.capped = true;
      issues.push({ path: '', message: `More than ${MAX_FIELDS} fields; the rest are skipped` });
    }
    return;
  }
  ctx.fields.push({ field, index });
}

function parsePlacement(raw: unknown, issues: SettingsIssue[]): SettingsPlacement {
  if (raw === undefined) {
    return {};
  }
  if (!isObject(raw)) {
    issues.push({ path: 'x-grafana-settings', message: 'Must be an object; ignored' });
    return {};
  }
  const placement: SettingsPlacement = {};
  const group = SETTINGS_GROUPS.find((candidate) => candidate.id === raw.group);
  if (group) {
    placement.group = group.id;
  } else if (raw.group !== undefined) {
    issues.push({ path: 'x-grafana-settings', message: `Unknown group ${JSON.stringify(raw.group)}; ignored` });
  }
  placement.title = asText(raw.title, MAX_TITLE_LENGTH, 'x-grafana-settings', issues);
  placement.description = asText(raw.description, MAX_DESCRIPTION_LENGTH, 'x-grafana-settings', issues);
  if (isSafeIconName(raw.icon)) {
    placement.icon = raw.icon;
  }
  placement.weight = asFiniteNumber(raw.weight);
  if (Array.isArray(raw.keywords)) {
    placement.keywords = raw.keywords.filter((k): k is string => typeof k === 'string');
  }
  return placement;
}

function emptyModel(pluginId: string, issues: SettingsIssue[]): SettingsModel {
  return { pluginId, placement: {}, sections: [], fields: [], fieldsByKey: createRecord(), issues };
}

/**
 * Turns a published schema into the model the form renders. Pure and total: nodes outside the vocabulary are
 * skipped and reported in `model.issues`, they never throw.
 */
export function parseSettingsSchema(item: SettingsSchemaItem): SettingsModel {
  const issues: SettingsIssue[] = [];
  try {
    return parseUnsafe(item, issues);
  } catch (err) {
    issues.push({
      path: '',
      message: `Schema could not be parsed: ${err instanceof Error ? err.message : String(err)}`,
    });
    return emptyModel(item?.pluginId ?? '', issues);
  }
}

function parseUnsafe(item: SettingsSchemaItem, issues: SettingsIssue[]): SettingsModel {
  const spec: unknown = item.schema?.spec;
  if (!isObject(spec)) {
    issues.push({ path: '', message: 'schema.spec is not an object' });
    return emptyModel(item.pluginId, issues);
  }
  lintAnnotations(spec, ROOT_ANNOTATIONS, '', issues);

  const secureValues: ParseContext['secureValues'] = new Map();
  const rawSecure: unknown = item.schema.secureValues;
  for (const entry of Array.isArray(rawSecure) ? rawSecure : []) {
    const secureKey = isObject(entry) ? asString(entry.key) : undefined;
    if (!isObject(entry) || !secureKey) {
      issues.push({ path: 'secureValues', message: 'Entries need a key; skipped' });
      continue;
    }
    secureValues.set(secureKey, { description: asString(entry.description), required: entry.required === true });
  }

  const declared: SettingsSection[] = [];
  const rawSections = spec['x-grafana-sections'];
  for (const entry of Array.isArray(rawSections) ? rawSections : []) {
    const id = isObject(entry) ? asString(entry.id) : undefined;
    if (!isObject(entry) || !id) {
      issues.push({ path: 'x-grafana-sections', message: 'Sections need an id; skipped' });
      continue;
    }
    if (declared.some((section) => section.id === id)) {
      issues.push({ path: 'x-grafana-sections', message: `Duplicate section ${id}; skipped` });
      continue;
    }
    declared.push({
      id,
      title:
        asText(entry.title, MAX_TITLE_LENGTH, 'x-grafana-sections', issues) ?? humanize(id).slice(0, MAX_TITLE_LENGTH),
      description: asText(entry.description, MAX_DESCRIPTION_LENGTH, 'x-grafana-sections', issues),
      collapsed: entry.collapsed === true,
      fields: [],
    });
  }
  if (rawSections !== undefined && !Array.isArray(rawSections)) {
    issues.push({ path: 'x-grafana-sections', message: 'Must be an array; ignored' });
  }

  const ctx: ParseContext = {
    secureValues,
    capped: false,
    consumedSecureKeys: [],
    sectionIds: declared.map((section) => section.id),
    issues,
    fields: [],
  };

  const rootRequired = Array.isArray(spec.required) ? spec.required.filter((r) => typeof r === 'string') : [];
  if (spec.properties !== undefined && !isObject(spec.properties)) {
    issues.push({ path: '', message: 'properties must be an object' });
  }
  const properties = isObject(spec.properties) ? spec.properties : {};
  Object.entries(properties).forEach(([name, raw], i) =>
    parseProperty(name, raw, { path: [], required: rootRequired }, ctx, i)
  );

  for (const key of secureValues.keys()) {
    if (!ctx.consumedSecureKeys.includes(key)) {
      issues.push({ path: 'secureValues', message: `${key} is listed but no writeOnly property has that name` });
    }
  }

  const sections: SettingsSection[] = [...declared];
  if (ctx.fields.some(({ field }) => field.sectionId === DEFAULT_SECTION_ID)) {
    sections.unshift({ id: DEFAULT_SECTION_ID, title: '', collapsed: false, fields: [] });
  }
  const sorted = [...ctx.fields].sort(
    (a, b) => (a.field.order ?? Infinity) - (b.field.order ?? Infinity) || a.index - b.index
  );
  const fields: SettingsField[] = [];
  const fieldsByKey = createRecord<SettingsField>();
  for (const { field } of sorted) {
    if (getOwn(fieldsByKey, field.key)) {
      issues.push({ path: field.key, message: 'Duplicate key; skipped' });
      continue;
    }
    setOwn(fieldsByKey, field.key, field);
    sections.find((section) => section.id === field.sectionId)?.fields.push(field);
  }
  const visibleSections = sections.filter((section) => section.fields.length > 0);
  for (const section of visibleSections) {
    fields.push(...section.fields);
  }

  let postSaveCheck: SettingsAction | undefined;
  const save = spec['x-grafana-save'];
  if (save !== undefined) {
    const id = isObject(save) ? asString(save.postSaveCheck) : undefined;
    if (id) {
      postSaveCheck = fields.find((field) => field.action?.id === id)?.action;
      if (!postSaveCheck) {
        issues.push({ path: 'x-grafana-save', message: `postSaveCheck ${id} matches no field action; ignored` });
      }
    } else if (!isObject(save) || save.postSaveCheck !== undefined) {
      issues.push({ path: 'x-grafana-save', message: 'Expected {postSaveCheck: actionId}; ignored' });
    }
  }

  return {
    pluginId: item.pluginId,
    title: asText(spec.title, MAX_TITLE_LENGTH, '', issues),
    description: asText(spec.description, MAX_DESCRIPTION_LENGTH, '', issues),
    placement: parsePlacement(spec['x-grafana-settings'], issues),
    sections: visibleSections,
    fields,
    fieldsByKey,
    postSaveCheck,
    issues,
  };
}
