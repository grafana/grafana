import { isEqual } from 'lodash';

import { t } from '@grafana/i18n';
import { type SettingsSchema } from '@grafana/runtime/internal';

import { parseSettingsSchema, type SettingsField, type SettingsModel } from './model';
import { isObject } from './paths';

export type DraftValidation<T> =
  | { readonly ok: true; readonly value: T }
  | { readonly ok: false; readonly reason: string };

export type PreviewDefinition = Readonly<Record<string, unknown>> & {
  readonly properties: Readonly<Record<string, unknown>>;
};

interface PreviewState {
  draft: string;
  item: SettingsSchema;
  model: SettingsModel;
  revision: number;
  error?: string;
}

export function resolvePreview(draft: string, item: SettingsSchema, previous?: PreviewState): PreviewState {
  const parsed = parsePreview(draft, item);
  const retained = previous?.item === item ? previous.model : undefined;
  const model = parsed.ok ? isolatePreview(parsed.value) : (retained ?? isolatePreview(parseSettingsSchema(item)));
  const unchanged = previous && (parsed.ok ? isEqual(previous.model, model) : Boolean(retained));
  return {
    draft,
    item,
    model: unchanged ? previous.model : model,
    revision: previous ? previous.revision + (unchanged ? 0 : 1) : 0,
    ...(parsed.ok ? {} : { error: parsed.reason }),
  };
}

function exceedsNestingLimit(value: unknown, depth: number): boolean {
  return (
    (isObject(value) || Array.isArray(value)) &&
    (depth > 32 || Object.values(value).some((child) => exceedsNestingLimit(child, depth + 1)))
  );
}

function readDefinition(text: string): DraftValidation<unknown> {
  try {
    const value: unknown = JSON.parse(text);
    return { ok: true, value };
  } catch (error) {
    return {
      ok: false,
      reason: error instanceof Error ? error.message : t('unified-settings.preview.invalid', 'Invalid schema'),
    };
  }
}

function validateDefinition(value: unknown): DraftValidation<PreviewDefinition> {
  const definition =
    isObject(value) && value.type === 'object' && isObject(value.properties)
      ? { ...value, properties: value.properties }
      : undefined;
  // Bound all input, including defaults and extension payloads, before the renderer traverses it.
  const validDefinition = definition && !exceedsNestingLimit(definition, 0);
  return validDefinition
    ? { ok: true, value: definition }
    : {
        ok: false,
        reason: definition
          ? t('unified-settings.preview.depth', 'Keep schema nesting within 32 levels.')
          : t('unified-settings.preview.shape', 'Use an object schema with type "object" and a properties object.'),
      };
}

export function parsePreviewDefinition(text: string): DraftValidation<PreviewDefinition> {
  const parsed: DraftValidation<unknown> =
    text.length > 100_000
      ? { ok: false, reason: t('unified-settings.preview.size', 'Keep the schema under 100,000 characters.') }
      : readDefinition(text);
  return parsed.ok ? validateDefinition(parsed.value) : parsed;
}

function validateModel(spec: PreviewDefinition, item: SettingsSchema): DraftValidation<SettingsModel> {
  const model = parseSettingsSchema({ ...item, spec: { ...item.spec, settings: { ...item.spec.settings, spec } } });
  return model.issues.length
    ? {
        ok: false,
        reason: model.issues
          .slice(0, 8)
          .map((issue) => `${issue.path}: ${issue.message}`)
          .join('\n'),
      }
    : { ok: true, value: model };
}

export function parsePreview(text: string, item: SettingsSchema): DraftValidation<SettingsModel> {
  const parsed = parsePreviewDefinition(text);
  return parsed.ok ? validateModel(parsed.value, item) : parsed;
}

export function isolatePreview(model: SettingsModel): SettingsModel {
  const fields: SettingsField[] = model.fields.map((field) => {
    const external =
      ['escape', 'datasource-picker', 'dashboard-picker'].includes(field.kind) || Boolean(field.optionsFrom);
    return {
      ...field,
      action: undefined,
      optionsFrom: undefined,
      escape: undefined,
      kind: external ? 'text' : field.kind,
      readOnly: external || field.readOnly,
      description: external
        ? `${field.description ?? ''} ${t('unified-settings.preview.external-field', 'This control needs the plugin or a live data source and is read-only in the preview.')}`.trim()
        : field.description,
    };
  });
  const fieldsByKey = Object.fromEntries(fields.map((field) => [field.key, field]));
  return {
    ...model,
    fields,
    fieldsByKey,
    postSaveCheck: undefined,
    sections: model.sections.map((section) => ({
      ...section,
      fields: section.fields.map((field) => fieldsByKey[field.key]),
    })),
  };
}
