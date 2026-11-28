/* Fixtures are JSON files; the invalid one deliberately breaks the schema types */
/* eslint-disable @typescript-eslint/consistent-type-assertions */
import { type SettingsJsonSchema, type SettingsSchemaItem, type SettingsSecureValue } from '../types';

import invalidNodes from './fixtures/invalid-nodes.json';
import llmNested from './fixtures/llm-nested.json';
import pocSettingsDemo from './fixtures/poc-settings-demo.json';
import reference from './fixtures/reference.json';

interface FixtureFile {
  settings: { spec: SettingsJsonSchema; secureValues?: unknown[] };
}

function toItem(pluginId: string, file: FixtureFile): SettingsSchemaItem {
  const { spec, secureValues } = structuredClone(file.settings);
  return {
    pluginId,
    name: pluginId,
    placement: {},
    schema: { spec, secureValues: secureValues as SettingsSecureValue[] | undefined },
  };
}

export const fixtures = {
  pocSettingsDemo: () => toItem('grafana-pocsettings-demo', pocSettingsDemo),
  reference: () => toItem('grafana-pocsettings-app', reference),
  llmNested: () => toItem('grafana-llm-app', llmNested),
  invalidNodes: () => toItem('broken-app', invalidNodes),
};
