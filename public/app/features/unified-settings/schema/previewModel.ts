import { isEqual } from 'lodash';

import { t } from '@grafana/i18n';
import { type SettingsSchema } from '@grafana/runtime/internal';

import { parseSettingsSchema, type SettingsField, type SettingsModel } from './model';
import { isObject } from './paths';

interface PreviewState {
  draft: string;
  item: SettingsSchema;
  model: SettingsModel;
  revision: number;
  error?: string;
}

export function resolvePreview(draft: string, item: SettingsSchema, previous?: PreviewState): PreviewState {
  try {
    const model = isolatePreview(parsePreview(draft, item));
    const unchanged = previous && isEqual(previous.model, model);
    return {
      draft,
      item,
      model: unchanged ? previous.model : model,
      revision: previous ? previous.revision + (unchanged ? 0 : 1) : 0,
    };
  } catch (err) {
    return {
      draft,
      item,
      model: previous?.model ?? isolatePreview(parseSettingsSchema(item)),
      revision: previous?.revision ?? 0,
      error: err instanceof Error ? err.message : t('unified-settings.preview.invalid', 'Invalid schema'),
    };
  }
}

export function parsePreview(text: string, item: SettingsSchema): SettingsModel {
  if (text.length > 100_000) {
    throw new Error(t('unified-settings.preview.size', 'Keep the schema under 100,000 characters.'));
  }
  const spec: unknown = JSON.parse(text);
  if (!isObject(spec) || spec.type !== 'object' || !isObject(spec.properties)) {
    throw new Error(
      t('unified-settings.preview.shape', 'Use an object schema with type "object" and a properties object.')
    );
  }
  // Bound all input, including defaults and extension payloads, before the renderer traverses it.
  const pending: Array<{ value: Record<string, unknown> | unknown[]; depth: number }> = [{ value: spec, depth: 0 }];
  while (pending.length) {
    const entry = pending.pop();
    if (!entry) {
      break;
    }
    if (entry.depth > 32) {
      throw new Error(t('unified-settings.preview.depth', 'Keep schema nesting within 32 levels.'));
    }
    for (const value of Object.values(entry.value)) {
      if (isObject(value) || Array.isArray(value)) {
        pending.push({ value, depth: entry.depth + 1 });
      }
    }
  }
  const model = parseSettingsSchema({ ...item, spec: { ...item.spec, settings: { ...item.spec.settings, spec } } });
  if (model.issues.length) {
    throw new Error(
      model.issues
        .slice(0, 8)
        .map((issue) => `${issue.path}: ${issue.message}`)
        .join('\n')
    );
  }
  return model;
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
