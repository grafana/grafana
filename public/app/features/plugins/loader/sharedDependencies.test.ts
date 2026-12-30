import type * as EChartsCore from 'echarts/core';

import * as grafanaData from '@grafana/data';
import * as grafanaRuntime from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { QueryField, RangeSlider, makeValue } from '@grafana/ui';
import { RangeSliderG14 } from '@grafana/ui/unstable';

import { sandboxPluginDependencies } from '../sandbox/pluginDependencies';

// SystemJS has to be imported before the sharedDependenciesMap
// oxfmt-ignore
import { SystemJS } from './systemjs';
import { PluginTable } from './PluginTable';
import { echartsDependencies, registerEChartsForPanel } from './echartsDependencies';
import { sharedDependenciesMap } from './sharedDependencies';
import { buildImportMap } from './utils';

describe('shared Grafana UI', () => {
  const pluginId = 'test:shared-ui-plugin';
  const dependencyId = 'package:@grafana/ui';

  beforeEach(() => {
    SystemJS.addImportMap({ imports: buildImportMap({ '@grafana/ui': sharedDependenciesMap['@grafana/ui'] }) });
  });

  afterEach(() => {
    setTestFlags({});
    SystemJS.delete(pluginId);
    SystemJS.delete(dependencyId);
    sandboxPluginDependencies.delete('@grafana/ui');
  });

  it.each([true, false])('resolves the plugin RangeSlider with V14 preview %s in both loaders', async (enabled) => {
    setTestFlags({ [FlagKeys.GrafanaDeprecationsV14]: enabled });
    const sandboxDependency = sandboxPluginDependencies.get('@grafana/ui');
    if (typeof sandboxDependency !== 'function') {
      throw new Error('Shared UI dependency is not registered as an async factory');
    }

    const [standard, sandbox] = await Promise.all([SystemJS.import('@grafana/ui'), sandboxDependency()]);
    const expected = enabled ? RangeSliderG14 : RangeSlider;
    expect(standard.RangeSlider).toBe(expected);
    expect(sandbox.RangeSlider).toBe(expected);
  });

  it('lets a plugin use Slate synchronously during execution and shares core component identities', async () => {
    let ui: { QueryField: typeof QueryField; makeValue: typeof makeValue };
    SystemJS.register(pluginId, ['@grafana/ui'], (_export) => ({
      setters: [(module) => (ui = module as typeof ui)],
      execute: () => {
        const value = ui.makeValue('first line\nsecond line', 'promql');
        _export({
          lines: value.document
            .getTexts()
            .map((text) => text.text)
            .toArray(),
          QueryField: ui.QueryField,
          makeValue: ui.makeValue,
        });
      },
    }));

    const [plugin, shared] = await Promise.all([SystemJS.import(pluginId), SystemJS.import('@grafana/ui')]);

    expect(plugin.lines).toEqual(['first line', 'second line']);
    expect(plugin.QueryField).toBe(QueryField);
    expect(plugin.makeValue).toBe(makeValue);
    expect(shared.Table).toBe(PluginTable);
    expect(shared.PanelPlugin).toBe(grafanaData.PanelPlugin);
    expect(shared.DataSourcePlugin).toBe(grafanaData.DataSourcePlugin);
    expect(shared.AppPlugin).toBe(grafanaData.AppPlugin);
    expect(shared.DataSourceApi).toBe(grafanaData.DataSourceApi);
  });

  it('shares the same Slate implementation with sandbox dependency resolution', async () => {
    const dependency = sandboxPluginDependencies.get('@grafana/ui');
    if (!dependency) {
      throw new Error('Shared UI dependency is not registered');
    }
    const sandboxUI = typeof dependency === 'function' ? await dependency() : dependency;
    const systemUI = await SystemJS.import('@grafana/ui');

    expect(sandboxUI.makeFragment('query').getTexts().first().text).toBe('query');
    expect(sandboxUI.Table).toBe(PluginTable);
    expect(sandboxUI.QueryField).toBe(systemUI.QueryField);
    expect(sandboxUI.makeValue).toBe(systemUI.makeValue);
    expect(sandboxUI.PanelPlugin).toBe(grafanaData.PanelPlugin);
  });
});

describe('shared Grafana data and runtime', () => {
  const pluginId = 'test:shared-data-runtime-plugin';
  const dependencies = ['@grafana/data', '@grafana/runtime'];

  beforeEach(() => {
    SystemJS.addImportMap({
      imports: buildImportMap({
        '@grafana/data': sharedDependenciesMap['@grafana/data'],
        '@grafana/runtime': sharedDependenciesMap['@grafana/runtime'],
      }),
    });
  });

  afterEach(() => {
    SystemJS.delete(pluginId);
    for (const dependency of dependencies) {
      SystemJS.delete(`package:${dependency}`);
      sandboxPluginDependencies.delete(dependency);
    }
  });

  it('provides synchronous data and runtime functions to a plugin', async () => {
    let data: typeof grafanaData;
    let runtime: typeof grafanaRuntime;
    SystemJS.register(pluginId, dependencies, (_export) => ({
      setters: [
        (module) => (data = module as typeof grafanaData),
        (module) => (runtime = module as typeof grafanaRuntime),
      ],
      execute: () => {
        const frame = data.toDataFrame({ fields: [{ name: 'count', values: [3, 5] }] });
        _export({
          values: frame.fields[0].values,
          canWrite: runtime.hasPermissionInMetadata('dashboards:write', {
            accessControl: { 'dashboards:write': true, 'dashboards:delete': false },
          }),
          canDelete: runtime.hasPermissionInMetadata('dashboards:delete', {
            accessControl: { 'dashboards:write': true, 'dashboards:delete': false },
          }),
        });
      },
    }));

    const plugin = await SystemJS.import(pluginId);

    expect(plugin.values).toEqual([3, 5]);
    expect(plugin.canWrite).toBe(true);
    expect(plugin.canDelete).toBe(false);
  });

  it('provides the same implementations to sandbox plugins', async () => {
    const dataDependency = sandboxPluginDependencies.get('@grafana/data');
    const runtimeDependency = sandboxPluginDependencies.get('@grafana/runtime');
    if (typeof dataDependency !== 'function' || typeof runtimeDependency !== 'function') {
      throw new Error('Shared data and runtime dependencies are not registered as async factories');
    }

    const [data, runtime] = await Promise.all([dataDependency(), runtimeDependency()]);

    expect(
      data.userHasPermissionInMetadata('dashboards:write', {
        accessControl: { 'dashboards:write': true },
      })
    ).toBe(true);
    expect(
      runtime.hasPermissionInMetadata('dashboards:write', {
        accessControl: { 'dashboards:write': true },
      })
    ).toBe(true);
    expect(data.PanelPlugin).toBe(grafanaData.PanelPlugin);
    expect(runtime.getBackendSrv).toBe(grafanaRuntime.getBackendSrv);
  });
});

describe('shared ECharts', () => {
  const paths = [
    'echarts/core',
    'echarts/charts',
    'echarts/components',
    'echarts/features',
    'echarts/renderers',
  ] as const;

  afterEach(() => {
    for (const path of paths) {
      SystemJS.delete(`package:${path}`);
      sandboxPluginDependencies.delete(path);
    }
  });

  it('registers ECharts only once when a listed external panel loads', () => {
    const { internal, valid } = grafanaData.PluginSignatureStatus;
    const addImportMap = jest.spyOn(SystemJS, 'addImportMap');
    try {
      for (const path of paths) {
        expect(sharedDependenciesMap).not.toHaveProperty(path);
      }
      registerEChartsForPanel({ id: 'piechart', signature: internal });
      registerEChartsForPanel({ id: 'canvas', signature: valid });
      registerEChartsForPanel({ id: 'piechart' });
      expect(addImportMap).not.toHaveBeenCalled();

      registerEChartsForPanel({ id: 'piechart', signature: valid });
      expect(addImportMap).toHaveBeenCalledWith({
        imports: Object.fromEntries(paths.map((path) => [path, `package:${path}`])),
      });
      registerEChartsForPanel({ id: 'grafana-relations-panel', signature: valid });
      expect(addImportMap).toHaveBeenCalledTimes(1);
    } finally {
      addImportMap.mockRestore();
    }
  });

  it('defers factories until import and resolves concurrent imports once', async () => {
    const factories = Object.fromEntries(paths.map((path) => [path, jest.fn(() => echartsDependencies[path]())]));
    const imports = buildImportMap(factories);
    expect(imports).toEqual({
      'echarts/core': 'package:echarts/core',
      'echarts/charts': 'package:echarts/charts',
      'echarts/components': 'package:echarts/components',
      'echarts/features': 'package:echarts/features',
      'echarts/renderers': 'package:echarts/renderers',
    });
    for (const factory of Object.values(factories)) {
      expect(factory).not.toHaveBeenCalled();
    }
    SystemJS.addImportMap({ imports });
    const [first, second] = await Promise.all([SystemJS.import('echarts/core'), SystemJS.import('echarts/core')]);
    expect(first).toBe(second);
    expect(first.version).toBe('6.1.0');
    expect(factories['echarts/core']).toHaveBeenCalledTimes(1);
    expect(factories['echarts/charts']).not.toHaveBeenCalled();
    const [charts, components, features, renderers] = await Promise.all(
      paths.slice(1).map((path) => SystemJS.import(path))
    );
    expect(typeof charts.PieChart).toBe('function');
    expect(typeof components.GridComponent).toBe('function');
    expect(typeof features.LabelLayout).toBe('function');
    expect(typeof renderers.CanvasRenderer).toBe('function');
    for (const path of paths) {
      expect(factories[path]).toHaveBeenCalledTimes(1);
      expect(sandboxPluginDependencies.has(path)).toBe(false);
    }
  });

  it('installs new modules from a separately loaded renderer without reinstalling host hooks', async () => {
    SystemJS.addImportMap({
      imports: buildImportMap(echartsDependencies),
    });
    const core = await SystemJS.import<typeof EChartsCore>('echarts/core');
    const install = jest.fn();
    const registerUpdateLifecycle = jest.fn();
    await jest.isolateModulesAsync(async () => {
      const { initializeECharts } = await import('@grafana/viz-renderer/runtime');
      const { defaultExtensions } = await import('@grafana/viz-renderer/echarts/defaults');
      initializeECharts({ ...core, registerUpdateLifecycle }, [install], defaultExtensions);
    });
    expect(install).toHaveBeenCalledTimes(1);
    expect(registerUpdateLifecycle).not.toHaveBeenCalled();
  });

  it('renders a consumer-registered pie through concurrent subpath imports', async () => {
    SystemJS.addImportMap({
      imports: buildImportMap(echartsDependencies),
    });
    const [charts, renderers, core] = await Promise.all([
      SystemJS.import('echarts/charts'),
      SystemJS.import('echarts/renderers'),
      SystemJS.import('echarts/core'),
    ]);
    core.use([charts.PieChart, renderers.SVGRenderer]);
    const chart = core.init(null, null, { renderer: 'svg', ssr: true, width: 300, height: 200 });
    try {
      chart.setOption({ animation: false, series: [{ type: 'pie', data: [{ value: 3 }] }] });
      expect(chart.renderToSVGString()).toContain('<path');
    } finally {
      chart.dispose();
    }
  });
});
