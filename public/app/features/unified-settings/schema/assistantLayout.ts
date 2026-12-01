import { type JSONSchema } from '@grafana/assistant';
import { t } from '@grafana/i18n';

import { isObject } from './paths';

const MAX_SECTIONS = 4;
const MAX_TITLE_LENGTH = 100;
const OTHER_SETTINGS = 'other-settings';

export function focusedLayoutInputSchema(fieldKeys: readonly string[]): JSONSchema {
  return {
    type: 'object',
    additionalProperties: false,
    required: ['sections'],
    properties: {
      sections: {
        type: 'array',
        minItems: 1,
        maxItems: MAX_SECTIONS,
        items: {
          type: 'object',
          additionalProperties: false,
          required: ['title', 'fields'],
          properties: {
            title: { type: 'string', minLength: 1, maxLength: MAX_TITLE_LENGTH },
            fields: { type: 'array', minItems: 1, items: { type: 'string', enum: [...fieldKeys] } },
          },
        },
      },
    },
  };
}

export function buildFocusedLayout(
  properties: Readonly<Record<string, unknown>>,
  fieldKeys: readonly string[],
  input: unknown
): Record<string, unknown> {
  if (!Array.isArray(input) || input.length === 0 || input.length > MAX_SECTIONS) {
    throw new Error('Provide one to four focus sections.');
  }

  const available = new Set(fieldKeys);
  const sections = input.map((section: unknown, index) => {
    const title = isObject(section) && typeof section.title === 'string' ? section.title.trim() : '';
    const fields: unknown = isObject(section) ? section.fields : undefined;
    if (
      !title ||
      title.length > MAX_TITLE_LENGTH ||
      !Array.isArray(fields) ||
      fields.length === 0 ||
      fields.length > fieldKeys.length ||
      !fields.every((field): field is string => typeof field === 'string' && available.has(field))
    ) {
      throw new Error('Each focus section needs a title and at least one existing field key.');
    }
    return { id: `focus-${index + 1}`, title, fields };
  });

  const placements = sections.flatMap(({ id, fields }) =>
    fields.map((field, order) => [field, { id, order }] as const)
  );
  const byField = new Map(placements);
  if (byField.size !== placements.length) {
    throw new Error('Place each field in at most one focus section.');
  }

  const layout = sections.map(({ id, title }) => ({ id, title }));
  const other = {
    id: OTHER_SETTINGS,
    title: t('unified-settings.assistant.other-settings', 'Other settings'),
    collapsed: true,
  };
  return {
    'x-grafana-sections': byField.size < Object.keys(properties).length ? [...layout, other] : layout,
    properties: placeFields(properties, byField),
  };
}

function placeFields(
  properties: Readonly<Record<string, unknown>>,
  placements?: ReadonlyMap<string, { id: string; order: number }>
): Record<string, unknown> {
  return Object.fromEntries(
    Object.entries(properties).map(([key, definition]) => [
      key,
      isObject(definition) ? placeField(definition, placements?.get(key)) : definition,
    ])
  );
}

function placeField(definition: Readonly<Record<string, unknown>>, placement?: { id: string; order: number }) {
  // Nested object properties flatten into the form and can override their parent's section.
  const nestedProperties =
    !placement &&
    definition.type === 'object' &&
    definition['x-grafana-escape'] === undefined &&
    isObject(definition.properties)
      ? { properties: placeFields(definition.properties) }
      : {};
  return {
    ...definition,
    ...nestedProperties,
    'x-grafana-section': placement?.id ?? OTHER_SETTINGS,
    ...(placement && { 'x-grafana-order': placement.order }),
  };
}
