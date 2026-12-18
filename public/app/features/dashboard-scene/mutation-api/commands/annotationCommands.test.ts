import { dataLayers, type SceneDataLayerProvider } from '@grafana/scenes';
import type { AnnotationQueryKind } from '@grafana/schema/dist/esm/schema/dashboard/v2';

import { DashboardAnnotationsDataLayer } from '../../scene/DashboardAnnotationsDataLayer';
import { DashboardDataLayerSet } from '../../scene/DashboardDataLayerSet';
import type { DashboardScene } from '../../scene/DashboardScene';
import { DashboardMutationClient } from '../DashboardMutationClient';
import type { MutationResult } from '../types';

const grafanaBuiltInLayer = (): DashboardAnnotationsDataLayer =>
  new DashboardAnnotationsDataLayer({
    name: 'Annotations & Alerts',
    isEnabled: true,
    isHidden: false,
    query: {
      builtIn: 1,
      datasource: { type: 'grafana', uid: '-- Grafana --' },
      enable: true,
      hide: true,
      iconColor: 'rgba(0, 211, 255, 1)',
      name: 'Annotations & Alerts',
      type: 'dashboard',
    },
  });

function buildMockScene(
  options: {
    editable?: boolean;
    isEditing?: boolean;
    annotationLayers?: SceneDataLayerProvider[];
    withDataLayerSet?: boolean;
  } = {}
): DashboardScene {
  const { editable = true, isEditing = false, annotationLayers = [], withDataLayerSet = true } = options;

  const dataLayerSet = withDataLayerSet ? new DashboardDataLayerSet({ annotationLayers }) : undefined;

  const state: Record<string, unknown> = {
    uid: 'test-dash',
    isEditing,
    $data: dataLayerSet,
  };
  const scene = {
    state,
    canEditDashboard: jest.fn(() => editable),
    isPlanning: jest.fn(() => false),
    recordEditMutation: jest.fn(),
    onEnterEditMode: jest.fn(() => {
      state.isEditing = true;
    }),
    activateSidebar: jest.fn(),
    forceRender: jest.fn(),
    publishEvent: undefined,
    setState: jest.fn((partial: Record<string, unknown>) => {
      Object.assign(state, partial);
    }),
  };
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- mock scene satisfies DashboardScene at runtime
  return scene as unknown as DashboardScene;
}

function makeAnnotationKind(name: string, overrides: Partial<AnnotationQueryKind['spec']> = {}): AnnotationQueryKind {
  return {
    kind: 'AnnotationQuery',
    spec: {
      name,
      enable: true,
      hide: false,
      iconColor: 'red',
      query: {
        kind: 'DataQuery',
        version: 'v0',
        group: 'prometheus',
        datasource: { name: 'prom-uid' },
        spec: { expr: 'changes(deploy_total[5m])' },
      },
      ...overrides,
    },
  };
}

describe('Annotation mutation commands', () => {
  let scene: ReturnType<typeof buildMockScene>;
  let client: DashboardMutationClient;

  beforeEach(() => {
    scene = buildMockScene({ editable: true });
    client = new DashboardMutationClient(scene);
  });

  describe('ADD_ANNOTATION', () => {
    it('adds an annotation layer', async () => {
      const result: MutationResult = await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('deploys') },
      });

      expect(result.success).toBe(true);
      expect(result.changes[0]).toEqual({
        path: '/annotations/deploys',
        previousValue: null,
        newValue: 'deploys',
      });

      const set = scene.state.$data as DashboardDataLayerSet;
      expect(set.state.annotationLayers).toHaveLength(1);
      expect(set.state.annotationLayers[0].state.name).toBe('deploys');
    });

    it('appends after existing layers when no position is given', async () => {
      scene = buildMockScene({
        editable: true,
        annotationLayers: [grafanaBuiltInLayer()],
      });
      client = new DashboardMutationClient(scene);

      const result = await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('deploys') },
      });

      expect(result.success).toBe(true);
      const set = scene.state.$data as DashboardDataLayerSet;
      expect(set.state.annotationLayers.map((l) => l.state.name)).toEqual(['Annotations & Alerts', 'deploys']);
    });

    it('inserts at the specified position', async () => {
      scene = buildMockScene({
        editable: true,
        annotationLayers: [grafanaBuiltInLayer()],
      });
      client = new DashboardMutationClient(scene);

      // First, add another annotation at the end.
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('errors') },
      });

      // Then, insert "deploys" between built-in and errors.
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('deploys'), position: 1 },
      });

      const set = scene.state.$data as DashboardDataLayerSet;
      expect(set.state.annotationLayers.map((l) => l.state.name)).toEqual([
        'Annotations & Alerts',
        'deploys',
        'errors',
      ]);
    });

    it('rejects duplicate annotation name', async () => {
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('deploys') },
      });

      const result = await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('deploys') },
      });

      expect(result.success).toBe(false);
      expect(result.error).toContain("Annotation 'deploys' already exists");
    });

    it('rejects a second built-in annotation', async () => {
      scene = buildMockScene({
        editable: true,
        annotationLayers: [grafanaBuiltInLayer()],
      });
      client = new DashboardMutationClient(scene);

      const result = await client.execute({
        type: 'ADD_ANNOTATION',
        payload: {
          annotation: makeAnnotationKind('Another Built-in', { builtIn: true }),
        },
      });

      expect(result.success).toBe(false);
      expect(result.error).toContain('built-in annotation');
    });
  });

  describe('UPDATE_ANNOTATION', () => {
    it('applies a partial spec, preserving untouched fields', async () => {
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('deploys', { iconColor: 'red' }) },
      });
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('errors') },
      });

      const result = await client.execute({
        type: 'UPDATE_ANNOTATION',
        payload: {
          name: 'deploys',
          annotation: { spec: { iconColor: 'green' } },
        },
      });

      expect(result.success).toBe(true);
      const set = scene.state.$data as DashboardDataLayerSet;
      expect(set.state.annotationLayers.map((l) => l.state.name)).toEqual(['deploys', 'errors']);
      const layer = set.state.annotationLayers[0] as DashboardAnnotationsDataLayer;
      expect(result.changes).toEqual([
        {
          path: '/annotations/deploys',
          previousValue: expect.objectContaining({
            kind: 'AnnotationQuery',
            spec: expect.objectContaining({ name: 'deploys', iconColor: 'red' }),
          }),
          newValue: expect.objectContaining({
            kind: 'AnnotationQuery',
            spec: expect.objectContaining({ name: 'deploys', iconColor: 'green' }),
          }),
        },
      ]);
      expect(layer.state.query.iconColor).toBe('green');
      expect(layer.state.query.datasource?.type).toBe('prometheus');
      expect(layer.state.query.target).toMatchObject({ expr: 'changes(deploy_total[5m])' });
    });

    it('adds an annotation with a description and changes it', async () => {
      const kind = makeAnnotationKind('deploys');
      const withDescription = { description: 'First' };
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: { ...kind, spec: { ...kind.spec, ...withDescription } } },
      });
      const set = scene.state.$data as DashboardDataLayerSet;
      const layerOf = () => set.state.annotationLayers[0] as DashboardAnnotationsDataLayer;
      expect(layerOf().state.query.description).toBe('First');

      const result = await client.execute({
        type: 'UPDATE_ANNOTATION',
        payload: { name: 'deploys', annotation: { spec: { description: 'Second' } } },
      });

      expect(layerOf().state.query.description).toBe('Second');
      expect(result.changes).toEqual([
        {
          path: '/annotations/deploys',
          previousValue: expect.objectContaining({
            spec: expect.objectContaining({ description: 'First', legacyOptions: { description: 'First' } }),
          }),
          newValue: expect.objectContaining({
            spec: expect.objectContaining({ description: 'Second', legacyOptions: { description: 'Second' } }),
          }),
        },
      ]);
    });

    it('clears a description when updated with an empty string', async () => {
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('deploys') },
      });
      await client.execute({
        type: 'UPDATE_ANNOTATION',
        payload: { name: 'deploys', annotation: { spec: { description: 'Production deploys' } } },
      });
      const set = scene.state.$data as DashboardDataLayerSet;
      const layerOf = () => set.state.annotationLayers[0] as DashboardAnnotationsDataLayer;
      expect(layerOf().state.query.description).toBe('Production deploys');

      const result = await client.execute({
        type: 'UPDATE_ANNOTATION',
        payload: { name: 'deploys', annotation: { spec: { description: '' } } },
      });

      expect(result.success).toBe(true);
      expect(layerOf().state.query.name).toBe('deploys');
      expect(layerOf().state.query.description).toBeUndefined();
    });

    it('deep-merges a nested query spec', async () => {
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('deploys') },
      });

      const result = await client.execute({
        type: 'UPDATE_ANNOTATION',
        payload: {
          name: 'deploys',
          annotation: { spec: { query: { spec: { expr: 'changes(deploy_total[10m])' } } } },
        },
      });

      expect(result.success).toBe(true);
      const set = scene.state.$data as DashboardDataLayerSet;
      const layer = set.state.annotationLayers[0] as DashboardAnnotationsDataLayer;
      expect(layer.state.query.datasource?.type).toBe('prometheus');
      expect(layer.state.query.datasource?.uid).toBe('prom-uid');
      expect(layer.state.query.target).toMatchObject({ expr: 'changes(deploy_total[10m])' });
    });

    it('replaces array fields wholesale (filter.ids)', async () => {
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: {
          annotation: makeAnnotationKind('deploys', { filter: { exclude: false, ids: [1, 2, 3] } }),
        },
      });

      const result = await client.execute({
        type: 'UPDATE_ANNOTATION',
        payload: {
          name: 'deploys',
          annotation: { spec: { filter: { ids: [9] } } },
        },
      });

      expect(result.success).toBe(true);
      const set = scene.state.$data as DashboardDataLayerSet;
      const layer = set.state.annotationLayers[0] as DashboardAnnotationsDataLayer;
      expect(layer.state.query.filter?.ids).toEqual([9]);
      expect(layer.state.query.filter?.exclude).toBe(false);
    });

    it('renames via partial spec.name', async () => {
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('old-name', { iconColor: 'blue' }) },
      });

      const result = await client.execute({
        type: 'UPDATE_ANNOTATION',
        payload: {
          name: 'old-name',
          annotation: { spec: { name: 'new-name' } },
        },
      });

      expect(result.success).toBe(true);
      const set = scene.state.$data as DashboardDataLayerSet;
      expect(set.state.annotationLayers.map((l) => l.state.name)).toEqual(['new-name']);
      expect((set.state.annotationLayers[0] as DashboardAnnotationsDataLayer).state.query.iconColor).toBe('blue');
    });

    it('treats an empty partial spec as a no-op', async () => {
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('deploys', { iconColor: 'orange' }) },
      });

      const result = await client.execute({
        type: 'UPDATE_ANNOTATION',
        payload: { name: 'deploys', annotation: { spec: {} } },
      });

      expect(result.success).toBe(true);
      const set = scene.state.$data as DashboardDataLayerSet;
      const layer = set.state.annotationLayers[0] as DashboardAnnotationsDataLayer;
      expect(layer.state.name).toBe('deploys');
      expect(layer.state.query.iconColor).toBe('orange');
    });

    it('returns error when annotation not found', async () => {
      const result = await client.execute({
        type: 'UPDATE_ANNOTATION',
        payload: {
          name: 'missing',
          annotation: { spec: { iconColor: 'green' } },
        },
      });

      expect(result.success).toBe(false);
      expect(result.error).toContain("Annotation 'missing' not found");
    });

    it('rejects renaming to a name that already exists', async () => {
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('A') },
      });
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('B') },
      });

      const result = await client.execute({
        type: 'UPDATE_ANNOTATION',
        payload: {
          name: 'A',
          annotation: { spec: { name: 'B' } },
        },
      });

      expect(result.success).toBe(false);
      expect(result.error).toContain("Annotation 'B' already exists");
      const set = scene.state.$data as DashboardDataLayerSet;
      expect(set.state.annotationLayers.map((l) => l.state.name)).toEqual(['A', 'B']);
    });
  });

  describe('REMOVE_ANNOTATION', () => {
    it('removes an annotation by name', async () => {
      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('deploys') },
      });

      const result = await client.execute({
        type: 'REMOVE_ANNOTATION',
        payload: { name: 'deploys' },
      });

      expect(result.success).toBe(true);
      const set = scene.state.$data as DashboardDataLayerSet;
      expect(set.state.annotationLayers).toHaveLength(0);
    });

    it('returns error for non-existent annotation', async () => {
      const result = await client.execute({
        type: 'REMOVE_ANNOTATION',
        payload: { name: 'missing' },
      });

      expect(result.success).toBe(false);
      expect(result.error).toContain("Annotation 'missing' not found");
    });

    it('rejects removing the built-in annotation', async () => {
      scene = buildMockScene({
        editable: true,
        annotationLayers: [grafanaBuiltInLayer()],
      });
      client = new DashboardMutationClient(scene);

      const result = await client.execute({
        type: 'REMOVE_ANNOTATION',
        payload: { name: 'Annotations & Alerts' },
      });

      expect(result.success).toBe(false);
      expect(result.error).toContain('built-in');
    });
  });

  describe('LIST_ANNOTATIONS', () => {
    it('returns all annotation layers in scene order', async () => {
      scene = buildMockScene({
        editable: true,
        annotationLayers: [grafanaBuiltInLayer()],
      });
      client = new DashboardMutationClient(scene);

      await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('deploys') },
      });

      const result = await client.execute({ type: 'LIST_ANNOTATIONS', payload: {} });

      expect(result.success).toBe(true);
      const data = result.data as { annotations: AnnotationQueryKind[] };
      expect(data.annotations.map((a) => a.spec.name)).toEqual(['Annotations & Alerts', 'deploys']);
    });

    it('returns an empty list when the dashboard has no data layer set', async () => {
      scene = buildMockScene({ editable: true, withDataLayerSet: false });
      client = new DashboardMutationClient(scene);

      const result = await client.execute({ type: 'LIST_ANNOTATIONS', payload: {} });

      expect(result.success).toBe(true);
      expect((result.data as { annotations: unknown[] }).annotations).toEqual([]);
    });

    it('skips non-annotation layers', async () => {
      scene = buildMockScene({
        editable: true,
        annotationLayers: [grafanaBuiltInLayer()],
      });
      client = new DashboardMutationClient(scene);

      // Inject a non-annotation provider to confirm filtering.
      const set = scene.state.$data as DashboardDataLayerSet;
      const fakeLayer = {
        state: { name: 'fake-layer' },
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- structural mock for filtering test
      } as unknown as SceneDataLayerProvider;
      set.setState({ annotationLayers: [...set.state.annotationLayers, fakeLayer] });

      const result = await client.execute({ type: 'LIST_ANNOTATIONS', payload: {} });
      const data = result.data as { annotations: AnnotationQueryKind[] };
      expect(data.annotations.map((a) => a.spec.name)).toEqual(['Annotations & Alerts']);
      expect(dataLayers.AnnotationsDataLayer).toBeDefined();
    });
  });

  describe('Permissions and validation', () => {
    it('rejects writes when dashboard is not editable', async () => {
      scene = buildMockScene({ editable: false });
      client = new DashboardMutationClient(scene);

      const result = await client.execute({
        type: 'ADD_ANNOTATION',
        payload: { annotation: makeAnnotationKind('deploys') },
      });

      expect(result.success).toBe(false);
      expect(result.error).toContain('Cannot edit dashboard');
    });

    it('rejects ADD_ANNOTATION with missing required spec.name', async () => {
      const result = await client.execute({
        type: 'ADD_ANNOTATION',
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- intentionally invalid for validation test
        payload: { annotation: { kind: 'AnnotationQuery', spec: {} } } as unknown as Record<string, unknown>,
      });

      expect(result.success).toBe(false);
      expect(result.error).toContain('Validation failed');
    });
  });
});
