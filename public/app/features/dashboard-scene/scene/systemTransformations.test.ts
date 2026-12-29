import {
  type CustomTransformOperator,
  getDefaultTimeRange,
  LoadingState,
  standardTransformersRegistry,
} from '@grafana/data';
import { setPluginImportUtils } from '@grafana/runtime';
import { SceneDataNode, SceneDataTransformer, SceneTimeRange, VizPanel } from '@grafana/scenes';
import { TABLE_TRANSFORMATIONS_OWNER } from 'app/features/table/constants';
import { getStandardTransformers } from 'app/features/transformers/standardTransformers';

import {
  EXTRACT_FIELDS_FIXTURE,
  frameWithLabels,
  mockSystemTransformationPlugins,
  registerPlugin,
  systemTransformationPluginImportUtils,
} from '../utils/systemTransformationTestUtils';
import { activateFullSceneTree } from '../utils/test-utils';

import { getResolvedSystemTransformations, NO_SYSTEM_TRANSFORMATIONS } from './systemTransformations';

setPluginImportUtils(systemTransformationPluginImportUtils);

const passThrough: CustomTransformOperator = () => (source) => source;

function buildPanel(applyPluginTransformations: boolean) {
  const transformer = new SceneDataTransformer({
    $data: new SceneDataNode({
      data: { state: LoadingState.Done, series: [frameWithLabels()], timeRange: getDefaultTimeRange() },
    }),
    transformations: [],
  });

  const panel = new VizPanel({
    applyPluginTransformations,
    pluginId: 'logs-table',
    $data: transformer,
    $timeRange: new SceneTimeRange({}),
  });

  activateFullSceneTree(panel);

  return { panel, transformer };
}

describe('getResolvedSystemTransformations', () => {
  beforeAll(() => {
    standardTransformersRegistry.setInit(getStandardTransformers);
  });

  beforeEach(() => {
    mockSystemTransformationPlugins.clear();
    registerPlugin('logs-table', (plugin) =>
      plugin.setSystemTransformations(() => ({ prepend: [EXTRACT_FIELDS_FIXTURE], append: [passThrough] }))
    );
  });

  it('returns what the plugin registered, with one identity until the pipeline changes', () => {
    const { transformer } = buildPanel(true);

    const resolved = getResolvedSystemTransformations(transformer);

    expect(resolved).toEqual({ prepend: [expect.objectContaining(EXTRACT_FIELDS_FIXTURE)], append: [passThrough] });
    expect(getResolvedSystemTransformations(transformer)).toBe(resolved);
  });

  it('leaves out viewer changes, which the plugin did not register', () => {
    const { panel, transformer } = buildPanel(true);

    panel.getRuntimeTransformations().set(TABLE_TRANSFORMATIONS_OWNER, [{ id: 'organize', options: {} }]);

    // Guards the premise: scenes runs the viewer's change in the same stage.
    expect(transformer.getResolvedSystemTransformations().append).toHaveLength(2);
    expect(getResolvedSystemTransformations(transformer).append).toEqual([passThrough]);
  });

  it('has nothing to show for viewer changes alone when the panel is not opted in', () => {
    const { panel, transformer } = buildPanel(false);

    panel.getRuntimeTransformations().set(TABLE_TRANSFORMATIONS_OWNER, [{ id: 'organize', options: {} }]);

    expect(transformer.getResolvedSystemTransformations().append).toHaveLength(1);
    expect(getResolvedSystemTransformations(transformer)).toBe(NO_SYSTEM_TRANSFORMATIONS);
  });
});
