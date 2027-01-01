import { map } from 'rxjs';
import { act, render, screen, waitFor } from 'test/test-utils';

import {
  type DataFrame,
  getDefaultTimeRange,
  LoadingState,
  standardTransformersRegistry,
  type SystemTransformationsSupplier,
} from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { setPluginImportUtils } from '@grafana/runtime';
import { SceneDataTransformer, SceneQueryRunner, SceneTimeRange, VizPanel } from '@grafana/scenes';
import { getStandardTransformers } from 'app/features/transformers/standardTransformers';

import {
  EXTRACT_FIELDS_FIXTURE,
  frameWithLabels,
  registerPlugin,
  systemTransformationPluginImportUtils,
} from '../../../utils/systemTransformationTestUtils';
import { activateFullSceneTree } from '../../../utils/test-utils';
import { PanelDataPaneNext } from '../PanelDataPaneNext';

import { QueryEditorContextWrapper } from './QueryEditorContextWrapper';
import { QueriesAndTransformationsView } from './Sidebar/QueriesAndTransformationsView';
import { TransformationEditorRenderer } from './TransformationEditorRenderer';

// The rest of the suite hands the editors their system transformations directly. This one starts from
// a real panel, so it covers the link that reads them.

jest.mock('./hooks/useAlertRulesForPanel', () => ({
  useAlertRulesForPanel: () => ({ alertRules: [], loading: false, isDashboardSaved: true }),
}));

setPluginImportUtils(systemTransformationPluginImportUtils);

const timeRange = getDefaultTimeRange();

function withField(frame: DataFrame, name: string): DataFrame {
  // `state` caches the display name of the field this copies.
  return { ...frame, fields: [...frame.fields, { ...frame.fields[0], name, state: undefined }] };
}

function queryResult(frame = frameWithLabels()) {
  return { state: LoadingState.Done, series: [frame], timeRange };
}

describe('system transformations of a real panel', () => {
  beforeAll(() => {
    standardTransformersRegistry.setInit(getStandardTransformers);
  });

  it.each<{ registers: string; name: string; supplier: SystemTransformationsSupplier }>([
    { registers: 'a config', name: 'Extract fields', supplier: () => [EXTRACT_FIELDS_FIXTURE] },
    {
      // The only kind that cannot be compared by value, so a new one is always a different pipeline.
      registers: 'a new custom operator on every call',
      name: 'Custom transformation (code defined)',
      supplier: () => [() => map((frames) => frames.map((frame) => withField(frame, 'level')))],
    },
  ])('keeps the fields from $registers in the editor while a refresh is transformed', async ({ name, supplier }) => {
    registerPlugin('logs-table', (plugin) => plugin.setSystemTransformations(supplier));

    const queryRunner = new SceneQueryRunner({ queries: [], data: queryResult(), runQueriesMode: 'manual' });
    const panel = new VizPanel({
      applyPluginTransformations: true,
      pluginId: 'logs-table',
      $timeRange: new SceneTimeRange({}),
      $data: new SceneDataTransformer({
        $data: queryRunner,
        transformations: [{ id: 'organize', options: {} }],
      }),
    });
    activateFullSceneTree(panel);

    const { user } = render(
      <QueryEditorContextWrapper dataPane={new PanelDataPaneNext({ panelRef: panel.getRef() })}>
        <QueriesAndTransformationsView />
        <TransformationEditorRenderer />
      </QueryEditorContextWrapper>
    );

    // The user cards remount once the drag and drop library has loaded.
    await waitFor(() => {
      expect(document.querySelector('[data-rfd-droppable-id="query-sidebar-transformations"]')).toBeInTheDocument();
    });
    expect(screen.getByTestId(selectors.components.Transforms.systemTransformationRow)).toHaveTextContent(name);

    await user.click(screen.getByRole('button', { name: 'Organize fields by name' }));

    const renameLevel = await screen.findByPlaceholderText('Rename level');

    await act(async () => queryRunner.setState({ data: queryResult(withField(frameWithLabels(), 'added')) }));

    // The refresh has reached the editor, so the row has been through the gap before its output landed.
    expect(await screen.findByPlaceholderText('Rename added')).toBeInTheDocument();
    // The same element, not one rebuilt in its place: a rebuilt row loses focus and a half-typed name.
    expect(screen.getByPlaceholderText('Rename level')).toBe(renameLevel);
  });
});
