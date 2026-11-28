/* Fixtures are JSON files; the invalid one deliberately breaks the schema types */
/* eslint-disable @typescript-eslint/consistent-type-assertions */
import { type SettingsSchema, type SettingsSchemaSecureValue } from '@grafana/runtime/internal';

import { type SettingsJsonSchema } from '../types';

import invalidNodes from './fixtures/invalid-nodes.json';
import llmNested from './fixtures/llm-nested.json';
import pocSettingsDemo from './fixtures/poc-settings-demo.json';
import reference from './fixtures/reference.json';

interface FixtureFile {
  settings: { spec: SettingsJsonSchema; secureValues?: unknown[] };
}

/** A SettingsSchema object as the plugins API serves it */
export function schemaItem(
  pluginId: string,
  spec: SettingsJsonSchema,
  secureValues?: SettingsSchemaSecureValue[]
): SettingsSchema {
  return {
    apiVersion: 'plugins.grafana.app/v0alpha1',
    kind: 'SettingsSchema',
    metadata: { name: pluginId, namespace: 'default' },
    spec: { pluginId, version: '1.0.0', settings: { spec, ...(secureValues ? { secureValues } : {}) } },
    status: {},
  };
}

function toItem(pluginId: string, file: FixtureFile): SettingsSchema {
  const { spec, secureValues } = structuredClone(file.settings);
  return schemaItem(pluginId, spec, secureValues as SettingsSchemaSecureValue[] | undefined);
}

export const fixtures = {
  pocSettingsDemo: () => toItem('grafana-pocsettings-demo', pocSettingsDemo),
  reference: () => toItem('grafana-pocsettings-app', reference),
  llmNested: () => toItem('grafana-llm-app', llmNested),
  invalidNodes: () => toItem('broken-app', invalidNodes),
};
