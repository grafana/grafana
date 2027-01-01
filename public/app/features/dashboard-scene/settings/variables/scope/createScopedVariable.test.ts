import { CustomVariable, sceneGraph, SceneVariableSet } from '@grafana/scenes';
import { defaultCustomVariableSpec, type VariableKind } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { dashboardAPIv2beta1 } from 'app/api/clients/dashboard/v2beta1';
import { AnnoKeyFolder, AnnoKeyUseCrossDashboardVariables } from 'app/features/apiserver/types';
import { dispatch } from 'app/store/store';

import { addVariable } from '../../../actions/variable/addVariable';
import { DashboardScene } from '../../../scene/DashboardScene';
import { fetchPredefinedVariables, getPredefinedOrigin, toControlSourceRef } from '../../../utils/predefinedVariables';
import { activateFullSceneTree } from '../../../utils/test-utils';

import { createScopedVariable } from './createScopedVariable';
import { getVariableCreateScope, isCreatingScopedVariable, setVariableCreateScope } from './variableCreateScope';

jest.mock('app/store/store', () => ({
  ...jest.requireActual('app/store/store'),
  dispatch: jest.fn(),
}));

jest.mock('../../../utils/predefinedVariables', () => ({
  ...jest.requireActual('../../../utils/predefinedVariables'),
  fetchPredefinedVariables: jest.fn(),
}));

const dispatchMock = jest.mocked(dispatch);
const fetchPredefinedVariablesMock = jest.mocked(fetchPredefinedVariables);
const initiateSpy = jest.spyOn(dashboardAPIv2beta1.endpoints.createVariable, 'initiate');

function sharedEnv(origin: Parameters<typeof toControlSourceRef>[0], name = 'env'): VariableKind {
  return {
    kind: 'CustomVariable',
    spec: { ...defaultCustomVariableSpec(), name, query: 'dev,prod', origin: toControlSourceRef(origin) },
  };
}

function setup({ annotations = {} }: { annotations?: Record<string, string> } = {}) {
  const env = new CustomVariable({ name: 'env', query: 'dev,prod' });
  const other = new CustomVariable({ name: 'other', query: 'a,b' });
  const set = new SceneVariableSet({ variables: [other, env] });
  const dashboard = new DashboardScene(
    {
      $variables: set,
      isEditing: true,
      meta: { canSave: true, folderUid: 'folder-a', k8s: { annotations } },
    },
    'v2'
  );
  activateFullSceneTree(dashboard);
  return { env, other, set, dashboard };
}

function useCrossDashboardVariablesAnnotation(dashboard: DashboardScene) {
  return dashboard.state.meta.k8s?.annotations?.[AnnoKeyUseCrossDashboardVariables];
}

beforeEach(() => {
  jest.clearAllMocks();
  initiateSpy.mockReturnValue(jest.fn());
  dispatchMock.mockReturnValue({ unwrap: () => Promise.resolve({}) });
});

describe('createScopedVariable', () => {
  it('creates a folder variable from the dashboard copy and opts the dashboard in to it', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([sharedEnv({ type: 'folder', folderUid: 'folder-a' })]);
    const { env, dashboard } = setup();

    expect(await createScopedVariable(env, 'folder')).toBe(true);

    const { variable } = initiateSpy.mock.calls[0][0];
    expect(variable.metadata).toEqual({ annotations: { [AnnoKeyFolder]: 'folder-a' } });
    expect(variable.spec).toMatchObject({ kind: 'CustomVariable', spec: { name: 'env', query: 'dev,prod' } });
    expect(useCrossDashboardVariablesAnnotation(dashboard)).toBe('{"global":"none","folder":["env"]}');

    const variables = sceneGraph.getVariables(dashboard).state.variables;
    // Injected variables come before the dashboard's own.
    expect(variables.map((v) => [v.state.name, getPredefinedOrigin(v.state.origin)?.type])).toEqual([
      ['env', 'folder'],
      ['other', undefined],
    ]);
    expect(variables.includes(env)).toBe(false);
    expect(dashboard.state.sidebar.getSelectedObject()?.state.key).toBe(variables[0].state.key);
  });

  it('creates a global variable without a folder and keeps an existing all-global opt-in', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([sharedEnv({ type: 'global' })]);
    const { env, dashboard } = setup({
      annotations: { [AnnoKeyUseCrossDashboardVariables]: '{"global":"all","folder":"none"}' },
    });

    expect(await createScopedVariable(env, 'global')).toBe(true);

    expect(initiateSpy.mock.calls[0][0].variable.metadata).toEqual({});
    expect(useCrossDashboardVariablesAnnotation(dashboard)).toBe('{"global":"all","folder":"none"}');
  });

  it('clears the chosen scope once the variable is created', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([sharedEnv({ type: 'global' })]);
    const { env } = setup();
    setVariableCreateScope(env.state.key, 'global');

    await createScopedVariable(env, 'global');

    expect(getVariableCreateScope(env.state.key)).toBe('dashboard');
  });

  it('keeps the dashboard copy and the opt-in unchanged when the create request fails', async () => {
    dispatchMock.mockReturnValue({ unwrap: () => Promise.reject(new Error('conflict')) });
    const { env, set, dashboard } = setup();

    expect(await createScopedVariable(env, 'folder')).toBe(false);

    expect(set.state.variables.includes(env)).toBe(true);
    expect(useCrossDashboardVariablesAnnotation(dashboard)).toBeUndefined();
  });

  it.each`
    desc                                                     | candidates
    ${'the variable list cannot be loaded'}                  | ${null}
    ${'a folder variable of the same name hides the global'} | ${[sharedEnv({ type: 'folder', folderUid: 'folder-a' })]}
  `('keeps the dashboard copy when $desc', async ({ candidates }) => {
    fetchPredefinedVariablesMock.mockResolvedValue(candidates);
    const { env, set, dashboard } = setup();

    expect(await createScopedVariable(env, 'global')).toBe(false);

    expect(initiateSpy).toHaveBeenCalledTimes(1);
    expect(set.state.variables.includes(env)).toBe(true);
    expect(useCrossDashboardVariablesAnnotation(dashboard)).toBeUndefined();
  });

  it('brings back the dashboard copy on undo and the shared variable on redo', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([sharedEnv({ type: 'folder', folderUid: 'folder-a' })]);
    const { env, dashboard } = setup();
    const { sidebar } = dashboard.state;
    await createScopedVariable(env, 'folder');
    const variableNames = () =>
      sceneGraph
        .getVariables(dashboard)
        .state.variables.map((v) => [v.state.name, getPredefinedOrigin(v.state.origin)?.type]);

    sidebar.undoAction();
    expect(variableNames()).toEqual([
      ['other', undefined],
      ['env', undefined],
    ]);

    sidebar.redoAction();
    expect(variableNames()).toEqual([
      ['env', 'folder'],
      ['other', undefined],
    ]);
  });

  it('keeps the shared variable when the add of the dashboard copy is undone too', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([sharedEnv({ type: 'folder', folderUid: 'folder-a' })]);
    const { env, set, dashboard } = setup();
    set.setState({ variables: set.state.variables.filter((v) => v !== env) });
    addVariable({ source: set, addedObject: env });
    await createScopedVariable(env, 'folder');

    dashboard.state.sidebar.undoAction();
    dashboard.state.sidebar.undoAction();

    expect(set.state.variables.map((v) => [v.state.name, getPredefinedOrigin(v.state.origin)?.type])).toEqual([
      ['env', 'folder'],
      ['other', undefined],
    ]);
    expect(useCrossDashboardVariablesAnnotation(dashboard)).toBe('{"global":"none","folder":["env"]}');
  });

  it.each`
    desc                          | folderUid
    ${'has no folder'}            | ${undefined}
    ${'is in the general folder'} | ${'general'}
  `('does not send a request for the folder scope when the dashboard $desc', async ({ folderUid }) => {
    const { env, set, dashboard } = setup();
    dashboard.setState({ meta: { ...dashboard.state.meta, folderUid } });

    expect(await createScopedVariable(env, 'folder')).toBe(false);

    expect(initiateSpy).not.toHaveBeenCalled();
    expect(set.state.variables.includes(env)).toBe(true);
  });

  it.each`
    desc         | change
    ${'edited'}  | ${(env: CustomVariable) => env.setState({ query: 'a,b' })}
    ${'deleted'} | ${(env: CustomVariable, set: SceneVariableSet) => set.setState({ variables: set.state.variables.filter((v) => v !== env) })}
  `('does not opt in when the variable is $desc while the request runs', async ({ change }) => {
    fetchPredefinedVariablesMock.mockResolvedValue([sharedEnv({ type: 'folder', folderUid: 'folder-a' })]);
    const { env, set, dashboard } = setup();
    dispatchMock.mockReturnValue({
      unwrap: () => {
        change(env, set);
        return Promise.resolve({});
      },
    });

    expect(await createScopedVariable(env, 'folder')).toBe(false);

    expect(useCrossDashboardVariablesAnnotation(dashboard)).toBeUndefined();
  });

  it('keeps the edited dashboard copy when the variable is edited while the request runs', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([sharedEnv({ type: 'folder', folderUid: 'folder-a' })]);
    const { env, set } = setup();
    dispatchMock.mockReturnValue({
      unwrap: () => {
        env.setState({ query: 'a,b' });
        return Promise.resolve({});
      },
    });

    await createScopedVariable(env, 'folder');

    expect(set.state.variables.includes(env)).toBe(true);
    expect(env.state.query).toBe('a,b');
  });

  it('opts in to both variables when two creates overlap', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([
      sharedEnv({ type: 'folder', folderUid: 'folder-a' }),
      sharedEnv({ type: 'folder', folderUid: 'folder-a' }, 'other'),
    ]);
    const { env, other, dashboard } = setup();

    const results = await Promise.all([createScopedVariable(env, 'folder'), createScopedVariable(other, 'folder')]);

    expect(results).toEqual([true, true]);
    expect(useCrossDashboardVariablesAnnotation(dashboard)).toBe('{"global":"none","folder":["env","other"]}');
  });

  it('marks the variable as being created until the create finishes', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([sharedEnv({ type: 'folder', folderUid: 'folder-a' })]);
    const { env } = setup();
    let duringRequest: boolean | undefined;
    dispatchMock.mockReturnValue({
      unwrap: () => {
        duringRequest = isCreatingScopedVariable(env.state.key);
        return Promise.resolve({});
      },
    });

    await createScopedVariable(env, 'folder');

    expect(duringRequest).toBe(true);
    expect(isCreatingScopedVariable(env.state.key)).toBe(false);
  });

  it('does not opt in when the dashboard is discarded while the request runs', async () => {
    fetchPredefinedVariablesMock.mockResolvedValue([sharedEnv({ type: 'folder', folderUid: 'folder-a' })]);
    const env = new CustomVariable({ name: 'env', query: 'dev,prod' });
    const dashboard = new DashboardScene(
      {
        $variables: new SceneVariableSet({ variables: [env] }),
        meta: { canSave: true, canEdit: true, folderUid: 'folder-a', k8s: { annotations: {} } },
      },
      'v2'
    );
    activateFullSceneTree(dashboard);
    dashboard.onEnterEditMode();
    dispatchMock.mockReturnValue({
      unwrap: () => {
        dashboard.exitEditMode({ skipConfirm: true, restoreInitialState: true });
        return Promise.resolve({});
      },
    });

    expect(await createScopedVariable(env, 'folder')).toBe(false);

    expect(useCrossDashboardVariablesAnnotation(dashboard)).toBeUndefined();
    expect(
      sceneGraph
        .getVariables(dashboard)
        .state.variables.map((v) => [v.state.name, getPredefinedOrigin(v.state.origin)?.type])
    ).toEqual([['env', undefined]]);
  });
});
