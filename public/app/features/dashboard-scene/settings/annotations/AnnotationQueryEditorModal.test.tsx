import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { type AnnotationQuery, type DataSourceInstanceSettings } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { type DataQuery } from '@grafana/schema';

import { DashboardAnnotationsDataLayer } from '../../scene/DashboardAnnotationsDataLayer';
import { DashboardDataLayerSet } from '../../scene/DashboardDataLayerSet';
import { DashboardScene } from '../../scene/DashboardScene';
import { activateFullSceneTree } from '../../utils/test-utils';

import { AnnotationQueryEditorModal } from './AnnotationQueryEditorModal';

const lokiDataSource = { uid: 'loki-uid', type: 'loki' } as DataSourceInstanceSettings;

let editorOnChange: ((annotation: AnnotationQuery) => void) | undefined;

jest.mock('app/features/datasources/components/picker/DataSourcePicker', () => ({
  DataSourcePicker: ({ onChange }: { onChange: (ds: DataSourceInstanceSettings) => void }) => (
    <button onClick={() => onChange(lokiDataSource)}>Pick Loki</button>
  ),
}));

let prepareOnMount: ((annotation: AnnotationQuery) => AnnotationQuery) | undefined;

jest.mock('app/features/annotations/components/StandardAnnotationQueryEditor', () => ({
  __esModule: true,
  default: function MockEditor(props: {
    annotation: AnnotationQuery;
    onChange: (annotation: AnnotationQuery) => void;
  }) {
    editorOnChange = props.onChange;
    jest.requireActual('react').useEffect(() => {
      if (prepareOnMount) {
        props.onChange(prepareOnMount(props.annotation));
      }
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, []);
    return <div>Annotation query editor</div>;
  },
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  useDataSourceInstance: (ref?: { uid?: string }) => ({ dataSource: { uid: ref?.uid, annotations: {} } }),
  useDataSourceInstanceSettings: (ref?: { uid?: string }) => ({ settings: { uid: ref?.uid } }),
}));

async function setup(query: Partial<DashboardAnnotationsDataLayer['state']['query']> = {}) {
  const layer = new DashboardAnnotationsDataLayer({
    name: 'Deploys',
    isEnabled: true,
    query: {
      name: 'Deploys',
      enable: true,
      iconColor: 'red',
      datasource: { uid: 'pg-uid', type: 'grafana-postgresql-datasource' },
      target: { refId: 'Anno', rawSql: 'SELECT 1' } as DataQuery,
      ...query,
    } as DashboardAnnotationsDataLayer['state']['query'],
  });
  const runLayer = jest.spyOn(layer, 'runLayer').mockImplementation(() => undefined);
  const dashboard = new DashboardScene({
    isEditing: true,
    $data: new DashboardDataLayerSet({ annotationLayers: [layer] }),
  });
  const deactivate = activateFullSceneTree(dashboard);
  const onClose = jest.fn();

  render(<AnnotationQueryEditorModal layer={layer} onClose={onClose} />);
  // Let the query editor's async data source lookups settle
  await act(async () => {});
  // Activating the dashboard runs its layers, which is not what these tests are about
  runLayer.mockClear();

  return { layer, runLayer, onClose, deactivate };
}

function editQuery(layer: DashboardAnnotationsDataLayer, rawSql: string) {
  act(() => {
    editorOnChange!({ ...layer.state.query, target: { refId: 'Anno', rawSql } as DataQuery });
  });
}

describe('AnnotationQueryEditorModal', () => {
  beforeEach(() => {
    editorOnChange = undefined;
    prepareOnMount = undefined;
  });

  it('keeps the control display settings when the data source type changes', async () => {
    const { layer, deactivate } = await setup({
      enable: false,
      datasource: { uid: 'prom-uid', type: 'prometheus' },
      hide: true,
      placement: 'inControlsMenu',
    });

    await act(async () => screen.getByText('Pick Loki').click());

    expect(layer.state.query.datasource).toEqual({ uid: 'loki-uid', type: 'loki' });
    expect(layer.state.query.placement).toBe('inControlsMenu');
    expect(layer.state.query.hide).toBe(true);
    act(() => deactivate());
  });

  it('updates the layer query without running the layer on every edit', async () => {
    const { layer, runLayer, deactivate } = await setup();

    editQuery(layer, 'SELECT 1 W');
    editQuery(layer, 'SELECT 1 WH');

    expect(layer.state.query.target).toEqual({ refId: 'Anno', rawSql: 'SELECT 1 WH' });
    expect(runLayer).not.toHaveBeenCalled();
    act(() => deactivate());
  });

  it('runs the layer once when closed after the query was edited', async () => {
    const { layer, runLayer, onClose, deactivate } = await setup();

    editQuery(layer, 'SELECT 2');
    expect(runLayer).not.toHaveBeenCalled();
    await userEvent.click(screen.getByText('Close'));

    expect(runLayer).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
    act(() => deactivate());
  });

  it('runs the layer when dismissed with the modal close icon after the query was edited', async () => {
    const { layer, runLayer, onClose, deactivate } = await setup();

    editQuery(layer, 'SELECT 2');
    expect(runLayer).not.toHaveBeenCalled();
    await userEvent.click(screen.getByTestId(selectors.components.Modal.closeButton));

    expect(runLayer).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
    act(() => deactivate());
  });

  it('does not run the layer when closed without edits', async () => {
    const { runLayer, onClose, deactivate } = await setup();

    await userEvent.click(screen.getByText('Close'));

    expect(runLayer).not.toHaveBeenCalled();
    expect(onClose).toHaveBeenCalledTimes(1);
    act(() => deactivate());
  });

  it('runs the layer with the prepared query after the data source changes', async () => {
    const { layer, runLayer, onClose, deactivate } = await setup();
    const preparedTarget = { refId: 'Anno', expr: '{job="app"}' } as DataQuery;
    prepareOnMount = (annotation) => ({ ...annotation, target: preparedTarget });

    await act(async () => screen.getByText('Pick Loki').click());

    expect(layer.state.query.target).toEqual(preparedTarget);
    // once for the data source change, once for the prepared query
    expect(runLayer).toHaveBeenCalledTimes(2);

    await userEvent.click(screen.getByText('Close'));

    expect(runLayer).toHaveBeenCalledTimes(2);
    expect(onClose).toHaveBeenCalledTimes(1);
    act(() => deactivate());
  });
});
