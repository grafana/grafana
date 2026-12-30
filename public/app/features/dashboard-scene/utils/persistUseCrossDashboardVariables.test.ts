import { CustomVariable, sceneGraph, SceneVariableSet, TextBoxVariable } from '@grafana/scenes';
import { AnnoKeyUseCrossDashboardVariables } from 'app/features/apiserver/types';

import { DashboardScene } from '../scene/DashboardScene';

import {
  applySavedPredefinedVariableValues,
  getPredefinedVariableValues,
  hasPredefinedVariableValueChanges,
  persistUseCrossDashboardVariables,
  parseUseCrossDashboardVariablesFromHost,
  writePredefinedVariableValues,
  type CrossDashboardVariablesHost,
} from './persistUseCrossDashboardVariables';
import { type PredefinedControlSourceRef, toControlSourceRef } from './predefinedVariables';

function createHost(annotations: Record<string, string> = {}): CrossDashboardVariablesHost {
  const meta = {
    k8s: { annotations: { ...annotations } },
  };

  return {
    state: { meta },
    setState: (next) => {
      Object.assign(meta, next.meta ?? {});
    },
    serializer: {
      getK8SMetadata: () => ({ annotations: { ...meta.k8s?.annotations } }),
      setK8SAnnotations: jest.fn((next) => {
        meta.k8s = { ...(meta.k8s ?? {}), annotations: next };
      }),
    },
    refreshPredefinedVariables: jest.fn().mockResolvedValue(undefined),
  };
}

describe('persistUseCrossDashboardVariables', () => {
  it('writes the annotation and refreshes injected variables', async () => {
    const host = createHost();

    await persistUseCrossDashboardVariables(host, { global: 'all', folder: 'none' });

    expect(host.state.meta.k8s?.annotations?.[AnnoKeyUseCrossDashboardVariables]).toBe(
      '{"global":"all","folder":"none"}'
    );
    expect(parseUseCrossDashboardVariablesFromHost(host)).toEqual({ global: 'all', folder: 'none' });
    expect(host.refreshPredefinedVariables).toHaveBeenCalled();
  });

  it('omits the annotation when both scopes are none', async () => {
    const host = createHost({
      [AnnoKeyUseCrossDashboardVariables]: '{"global":"all","folder":"all"}',
    });

    await persistUseCrossDashboardVariables(host, { global: 'none', folder: 'none' });

    expect(host.state.meta.k8s?.annotations?.[AnnoKeyUseCrossDashboardVariables]).toBeUndefined();
    expect(parseUseCrossDashboardVariablesFromHost(host)).toBeUndefined();
  });
});

describe('predefined variable values', () => {
  const globalOrigin: PredefinedControlSourceRef = { type: 'global', defaultCurrent: { text: 'dev', value: 'dev' } };
  const folderOrigin: PredefinedControlSourceRef = {
    type: 'folder',
    folderUid: 'folder-1',
    defaultCurrent: { text: 'eu', value: 'eu' },
  };

  function setup(annotation: unknown, values: { env?: string; region?: string; note?: string } = {}) {
    const env = new CustomVariable({
      name: 'env',
      query: 'dev,prod',
      value: values.env ?? 'dev',
      text: values.env ?? 'dev',
      origin: toControlSourceRef(globalOrigin),
    });
    const region = new CustomVariable({
      name: 'region',
      query: 'eu,us',
      value: values.region ?? 'eu',
      text: values.region ?? 'eu',
      origin: toControlSourceRef(folderOrigin),
    });
    const note = new TextBoxVariable({ name: 'note', value: values.note ?? 'hello' });
    const dashboard = new DashboardScene(
      {
        $variables: new SceneVariableSet({ variables: [env, region, note] }),
        meta: {
          k8s: {
            annotations: annotation ? { [AnnoKeyUseCrossDashboardVariables]: JSON.stringify(annotation) } : {},
          },
        },
      },
      'v2'
    );
    return { dashboard, env, region };
  }

  it('returns only values that differ from the definition default, tagged with their origin', () => {
    const { dashboard } = setup({ global: 'all', folder: 'all' }, { env: 'prod', note: 'changed' });

    expect(getPredefinedVariableValues(dashboard)).toEqual({
      env: { origin: 'global', text: 'prod', value: 'prod' },
    });
  });

  it('records the folder for folder variables', () => {
    const { dashboard } = setup({ global: 'all', folder: 'all' }, { region: 'us' });

    expect(getPredefinedVariableValues(dashboard)).toEqual({
      region: { origin: 'folder', folderUid: 'folder-1', text: 'us', value: 'us' },
    });
  });

  it('reports a change when a live value differs from the saved one', () => {
    expect(hasPredefinedVariableValueChanges(setup({ global: 'all', folder: 'all' }, { env: 'prod' }).dashboard)).toBe(
      true
    );
  });

  it('reports no change when the live values match what is saved', () => {
    const saved = { global: 'all', folder: 'all', values: { env: { origin: 'global', text: 'prod', value: 'prod' } } };

    expect(hasPredefinedVariableValueChanges(setup(saved, { env: 'prod' }).dashboard)).toBe(false);
  });

  it('reports a change when a saved value is set back to the default', () => {
    const saved = { global: 'all', folder: 'all', values: { env: { origin: 'global', text: 'prod', value: 'prod' } } };

    expect(hasPredefinedVariableValueChanges(setup(saved).dashboard)).toBe(true);
  });

  it('keeps saved values for names with no injected variable', () => {
    const zone = { origin: 'global', text: 'b', value: 'b' };
    const note = { origin: 'global', text: 'shadowed', value: 'shadowed' };
    const saved = { global: 'all', folder: 'all', values: { zone, note } };
    const { dashboard } = setup(saved, { env: 'prod' });

    expect(hasPredefinedVariableValueChanges(setup(saved).dashboard)).toBe(false);

    writePredefinedVariableValues(dashboard);

    expect(parseUseCrossDashboardVariablesFromHost(dashboard)?.values).toEqual({
      env: { origin: 'global', text: 'prod', value: 'prod' },
      note,
      zone,
    });
  });

  describe('definition without a default', () => {
    function setupWithoutDefault(annotation: unknown) {
      const { dashboard } = setup(annotation);
      sceneGraph.getVariables(dashboard).setState({
        variables: [
          new CustomVariable({
            name: 'zone',
            query: 'a,b',
            value: 'a',
            text: 'a',
            origin: toControlSourceRef({ type: 'global' }),
          }),
        ],
      });
      return dashboard;
    }

    it('does not save the value the scene picked', () => {
      const dashboard = setupWithoutDefault({ global: 'all', folder: 'all' });

      expect(getPredefinedVariableValues(dashboard)).toEqual({});
      expect(hasPredefinedVariableValueChanges(dashboard)).toBe(false);
    });

    it('keeps a value already saved for it', () => {
      const zone = { origin: 'global', text: 'b', value: 'b' };
      const dashboard = setupWithoutDefault({ global: 'all', folder: 'all', values: { zone } });

      expect(hasPredefinedVariableValueChanges(dashboard)).toBe(false);
    });
  });

  it('reports no change when the dashboard is not opted in', () => {
    expect(hasPredefinedVariableValueChanges(setup(undefined, { env: 'prod' }).dashboard)).toBe(false);
  });

  it('writes the live values into the annotation, and the returned function restores it', () => {
    const { dashboard } = setup({ global: 'all', folder: 'all' }, { env: 'prod' });

    const restore = writePredefinedVariableValues(dashboard);

    expect(parseUseCrossDashboardVariablesFromHost(dashboard)?.values).toEqual({
      env: { origin: 'global', text: 'prod', value: 'prod' },
    });

    restore();

    expect(parseUseCrossDashboardVariablesFromHost(dashboard)).toEqual({ global: 'all', folder: 'all' });
  });

  it('shows saved values on the live variables and resets the rest to their default', () => {
    const saved = { global: 'all', folder: 'all', values: { env: { origin: 'global', text: 'prod', value: 'prod' } } };
    const { dashboard, env, region } = setup(saved, { region: 'us' });

    applySavedPredefinedVariableValues(dashboard);

    expect(env.state.value).toBe('prod');
    expect(region.state.value).toBe('eu');
  });
});
