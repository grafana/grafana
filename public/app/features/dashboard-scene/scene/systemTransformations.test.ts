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

import { getPluginTransformations, NO_SYSTEM_TRANSFORMATIONS } from './systemTransformations';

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

describe('getPluginTransformations', () => {
  beforeAll(() => {
    standardTransformersRegistry.setInit(getStandardTransformers);
  });

  beforeEach(() => {
    mockSystemTransformationPlugins.clear();
    registerPlugin('logs-table', (plugin) =>
      plugin.setSystemTransformations(() => ({ prepend: [EXTRACT_FIELDS_FIXTURE], append: [passThrough] }))
    );
  });

  it('returns what the plugin registered', () => {
    const { panel, transformer } = buildPanel(true);

    expect(getPluginTransformations(panel, transformer.getResolvedSystemTransformations())).toEqual({
      prepend: [expect.objectContaining(EXTRACT_FIELDS_FIXTURE)],
      append: [passThrough],
    });
  });

  it('leaves out viewer changes, which the plugin did not register', () => {
    const { panel, transformer } = buildPanel(true);

    panel.getRuntimeTransformations().set(TABLE_TRANSFORMATIONS_OWNER, [{ id: 'organize', options: {} }]);

    const resolved = transformer.getResolvedSystemTransformations();

    // Guards the premise: scenes runs the viewer's change in the same stage.
    expect(resolved.append).toHaveLength(2);
    expect(getPluginTransformations(panel, resolved).append).toEqual([passThrough]);
  });

  it('has nothing to show for viewer changes alone when the panel is not opted in', () => {
    const { panel, transformer } = buildPanel(false);

    panel.getRuntimeTransformations().set(TABLE_TRANSFORMATIONS_OWNER, [{ id: 'organize', options: {} }]);

    const resolved = transformer.getResolvedSystemTransformations();

    expect(resolved.append).toHaveLength(1);
    expect(getPluginTransformations(panel, resolved)).toEqual(NO_SYSTEM_TRANSFORMATIONS);
  });
});
