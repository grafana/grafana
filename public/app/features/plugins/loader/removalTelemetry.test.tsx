import { render } from '@testing-library/react';

import { FieldType, PluginContextProvider, type PluginMeta, PluginSignatureStatus, PluginType } from '@grafana/data';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import type { TimeRangeProvider, buildScaleKey } from '@grafana/ui';
import { setRemovalUsageReporter } from '@grafana/ui/internal';
import { initRemovalTelemetry } from 'app/core/services/echo/backends/grafana-javascript-agent/removalTelemetry';

import { getPluginLoadData } from '../sandbox/codeLoader';
import { sandboxPluginDependencies } from '../sandbox/pluginDependencies';
import { importPluginModuleInSandbox } from '../sandbox/sandboxPluginLoader';

// SystemJS has to be imported before the sharedDependenciesMap
// oxfmt-ignore
import { SystemJS } from './systemjs';
import { sharedDependenciesMap } from './sharedDependencies';
import { buildImportMap } from './utils';

type SharedUI = { TimeRangeProvider: typeof TimeRangeProvider; buildScaleKey: typeof buildScaleKey };

// jsdom cannot create the sandbox realm. Run its AMD factory through the loader's define endowment.
jest.mock('@locker/near-membrane-dom', () => ({
  __esModule: true,
  default: (_window: Window, { endowments }: { endowments: PropertyDescriptorMap }) => ({
    evaluate: () =>
      endowments.define.value(['@grafana/ui'], (ui: SharedUI) => ({
        plugin: { panel: () => <ui.TimeRangeProvider>panel</ui.TimeRangeProvider> },
        buildScaleKey: ui.buildScaleKey,
      })),
  }),
}));
jest.mock('../sandbox/codeLoader');
jest.mock('../sandbox/documentSandbox');
jest.mock('../sandbox/distortions');

function meta(id: string, version: string): PluginMeta {
  return {
    id,
    name: id,
    type: PluginType.panel,
    module: '',
    baseUrl: '',
    signature: PluginSignatureStatus.valid,
    info: {
      author: { name: '' },
      description: '',
      links: [],
      logos: { large: '', small: '' },
      screenshots: [],
      updated: '',
      version,
    },
  };
}

afterEach(() => {
  setTestFlags({});
  setRemovalUsageReporter(undefined);
  SystemJS.delete('package:@grafana/ui');
  sandboxPluginDependencies.delete('@grafana/ui');
});

describe.each(['SystemJS', 'sandbox'])('%s shared UI', (loader) => {
  it.each([false, true])('reports first use for each plugin when enabled=%s', async (enabled) => {
    setTestFlags({ [FlagKeys.GrafanaDeprecationsV14]: enabled });
    const pushEvent = jest.fn();
    initRemovalTelemetry({ pushEvent }, 'abc123');
    expect(pushEvent.mock.calls).toEqual(
      enabled ? [['grafana_removal_coverage', { build: 'abc123', targetMajor: '14' }]] : []
    );
    pushEvent.mockClear();

    SystemJS.addImportMap({ imports: buildImportMap({ '@grafana/ui': sharedDependenciesMap['@grafana/ui'] }) });
    const plugins = [meta(`first-panel-${enabled}`, '1.0'), meta(`second-panel-${enabled}`, '2.0')];
    const loaded = [];
    for (const plugin of plugins) {
      if (loader === 'sandbox') {
        jest.mocked(getPluginLoadData).mockResolvedValue(plugin);
        loaded.push(await importPluginModuleInSandbox({ pluginId: plugin.id }));
      } else {
        SystemJS.register(plugin.id, ['@grafana/ui'], (publish) => {
          let ui: SharedUI;
          return {
            setters: [(module) => (ui = module as SharedUI)],
            execute: () => {
              publish({
                plugin: { panel: () => <ui.TimeRangeProvider>panel</ui.TimeRangeProvider> },
                buildScaleKey: ui.buildScaleKey,
              });
            },
          };
        });
        loaded.push(await SystemJS.import(plugin.id));
        SystemJS.delete(plugin.id);
      }
    }
    expect(pushEvent).toHaveBeenCalledTimes(0);
    for (const [index, module] of loaded.entries()) {
      const Panel = module.plugin.panel;
      const tree = (
        <PluginContextProvider meta={plugins[index]}>
          <Panel />
        </PluginContextProvider>
      );
      render(tree).unmount();
      render(tree).unmount();
      expect(module.buildScaleKey({ unit: 'ms' }, FieldType.number)).toBe('ms/na-na/na-na/auto/linear/na/number');
    }
    const fields = { build: 'abc123', targetMajor: '14' };
    expect(pushEvent.mock.calls).toEqual(
      enabled
        ? [
            [
              'grafana_removal_usage',
              { ...fields, api: 'TimeRangeProvider', pluginId: plugins[0].id, pluginVersion: '1.0' },
            ],
            ['grafana_removal_usage', { ...fields, api: 'buildScaleKey' }],
            [
              'grafana_removal_usage',
              { ...fields, api: 'TimeRangeProvider', pluginId: plugins[1].id, pluginVersion: '2.0' },
            ],
          ]
        : []
    );
  });
});
