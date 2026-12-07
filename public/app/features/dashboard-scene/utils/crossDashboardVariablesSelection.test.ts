import {
  defaultCustomVariableSpec,
  defaultDatasourceVariableSpec,
  defaultIntervalVariableSpec,
  defaultQueryVariableSpec,
  defaultTextVariableSpec,
  type VariableKind,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { AnnoKeyUseCrossDashboardVariables } from 'app/features/apiserver/types';

import {
  applyUseCrossDashboardVariables,
  countPredefinedVariableOrigins,
  getGlobalVariablesMode,
  getPredefinedVariableDependents,
  isPredefinedNameSelected,
  isScopeNameSelected,
  mayInjectAnyPredefinedVariables,
  parseUseCrossDashboardVariables,
  resolvePredefinedVariablesForDashboard,
  serializeUseCrossDashboardVariables,
  setScopeAll,
  setShownScopeNames,
  toggleSelectionName,
  toggleScopeName,
  withDependenciesSelected,
  writeUseCrossDashboardVariables,
} from './crossDashboardVariablesSelection';
import { toControlSourceRef } from './predefinedVariables';

function makeVar(name: string, origin: 'global' | 'folder'): VariableKind {
  return {
    kind: 'CustomVariable',
    spec: {
      ...defaultCustomVariableSpec(),
      name,
      query: 'a,b',
      origin: toControlSourceRef(origin === 'global' ? { type: 'global' } : { type: 'folder', folderUid: 'folder-1' }),
    },
  };
}

function makeOrigin(origin: 'global' | 'folder') {
  return toControlSourceRef(origin === 'global' ? { type: 'global' } : { type: 'folder', folderUid: 'folder-1' });
}

function makeDatasourceVar(name: string, origin: 'global' | 'folder'): VariableKind {
  return {
    kind: 'DatasourceVariable',
    spec: { ...defaultDatasourceVariableSpec(), name, pluginId: 'prometheus', origin: makeOrigin(origin) },
  };
}

function makeQueryVar(name: string, datasourceName: string, origin: 'global' | 'folder'): VariableKind {
  return {
    kind: 'QueryVariable',
    spec: {
      ...defaultQueryVariableSpec(),
      name,
      query: { kind: 'DataQuery', group: 'prometheus', version: 'v0', datasource: { name: datasourceName }, spec: {} },
      origin: makeOrigin(origin),
    },
  };
}

const globalsAndFolder = [makeVar('region', 'global'), makeVar('env', 'global'), makeVar('cluster', 'folder')];

describe('parseUseCrossDashboardVariables', () => {
  it('returns undefined when the annotation is absent', () => {
    expect(parseUseCrossDashboardVariables(undefined)).toBeUndefined();
    expect(parseUseCrossDashboardVariables({})).toBeUndefined();
    expect(parseUseCrossDashboardVariables({ [AnnoKeyUseCrossDashboardVariables]: '' })).toBeUndefined();
  });

  it('parses all / none / name arrays and treats a missing scope as none', () => {
    expect(
      parseUseCrossDashboardVariables({
        [AnnoKeyUseCrossDashboardVariables]: '{"global":"all","folder":"none"}',
      })
    ).toEqual({ global: 'all', folder: 'none' });

    expect(
      parseUseCrossDashboardVariables({
        [AnnoKeyUseCrossDashboardVariables]: '{"global":["env","ds"],"folder":["cluster"]}',
      })
    ).toEqual({ global: ['env', 'ds'], folder: ['cluster'] });

    expect(
      parseUseCrossDashboardVariables({
        [AnnoKeyUseCrossDashboardVariables]: '{"global":"all"}',
      })
    ).toEqual({ global: 'all', folder: 'none' });

    expect(
      parseUseCrossDashboardVariables({
        [AnnoKeyUseCrossDashboardVariables]: '{"global":[],"folder":"all"}',
      })
    ).toEqual({ global: 'none', folder: 'all' });
  });

  it('treats invalid JSON as undefined (same as absent)', () => {
    expect(
      parseUseCrossDashboardVariables({
        [AnnoKeyUseCrossDashboardVariables]: '{not-json',
      })
    ).toBeUndefined();

    expect(
      parseUseCrossDashboardVariables({
        [AnnoKeyUseCrossDashboardVariables]: '["env"]',
      })
    ).toBeUndefined();

    expect(
      parseUseCrossDashboardVariables({
        [AnnoKeyUseCrossDashboardVariables]: '{"global":123}',
      })
    ).toBeUndefined();

    expect(
      parseUseCrossDashboardVariables({
        [AnnoKeyUseCrossDashboardVariables]: '{"global":"all","folder":[1]}',
      })
    ).toBeUndefined();
  });
});

describe('serializeUseCrossDashboardVariables', () => {
  it('omits the annotation when both scopes are none', () => {
    expect(serializeUseCrossDashboardVariables({ global: 'none', folder: 'none' })).toBeUndefined();
    expect(serializeUseCrossDashboardVariables({ global: [], folder: [] })).toBeUndefined();
  });

  it('writes both scopes as a JSON object', () => {
    expect(serializeUseCrossDashboardVariables({ global: 'all', folder: 'all' })).toBe(
      '{"global":"all","folder":"all"}'
    );
    expect(serializeUseCrossDashboardVariables({ global: 'all', folder: 'none' })).toBe(
      '{"global":"all","folder":"none"}'
    );
    expect(serializeUseCrossDashboardVariables({ global: ['env', 'ds'], folder: ['cluster'] })).toBe(
      '{"global":["ds","env"],"folder":["cluster"]}'
    );
  });

  it('sorts name arrays so uncheck-then-recheck serializes the same', () => {
    const original = serializeUseCrossDashboardVariables({ global: ['region', 'env'], folder: 'none' });
    expect(original).toBe('{"global":["env","region"],"folder":"none"}');
    expect(serializeUseCrossDashboardVariables({ global: ['env', 'region'], folder: 'none' })).toBe(original);

    const afterUncheck = toggleScopeName(['region', 'env'], 'region', false, ['region', 'env']);
    const afterRecheck = toggleScopeName(afterUncheck, 'region', true, ['region', 'env']);
    expect(serializeUseCrossDashboardVariables({ global: afterRecheck, folder: 'none' })).toBe(original);
  });
});

describe('writeUseCrossDashboardVariables', () => {
  it('sets the annotation for an opted-in selection and deletes it for none', () => {
    const annotations: Record<string, string> = { keep: 'yes' };

    writeUseCrossDashboardVariables(annotations, { global: 'all', folder: 'none' });
    expect(annotations).toEqual({
      keep: 'yes',
      [AnnoKeyUseCrossDashboardVariables]: '{"global":"all","folder":"none"}',
    });

    writeUseCrossDashboardVariables(annotations, { global: 'none', folder: 'none' });
    expect(annotations).toEqual({ keep: 'yes' });
  });

  it('drops grafana.app/ignorePredefinedVariables on persist', () => {
    // Older dashboards may still carry this unread denylist. Persist must delete it
    // or the key is copied into every later save.
    const annotations: Record<string, string> = {
      'grafana.app/ignorePredefinedVariables': 'global:*,folder:*',
      keep: 'yes',
    };

    writeUseCrossDashboardVariables(annotations, { global: ['env'], folder: 'none' });
    expect(Object.keys(annotations)).toEqual(['keep', AnnoKeyUseCrossDashboardVariables]);
    expect(annotations).toEqual({
      keep: 'yes',
      [AnnoKeyUseCrossDashboardVariables]: '{"global":["env"],"folder":"none"}',
    });

    writeUseCrossDashboardVariables(annotations, { global: 'none', folder: 'none' });
    expect(annotations).toEqual({ keep: 'yes' });
  });
});

describe('applyUseCrossDashboardVariables', () => {
  it('keeps every variable when both scopes are all', () => {
    expect(
      applyUseCrossDashboardVariables(globalsAndFolder, { global: 'all', folder: 'all' }).map((v) => v.spec.name)
    ).toEqual(['region', 'env', 'cluster']);
  });

  it('keeps none when both scopes are none', () => {
    expect(applyUseCrossDashboardVariables(globalsAndFolder, { global: 'none', folder: 'none' })).toEqual([]);
  });

  it('keeps only globals when folder is none', () => {
    expect(
      applyUseCrossDashboardVariables(globalsAndFolder, { global: 'all', folder: 'none' }).map((v) => v.spec.name)
    ).toEqual(['region', 'env']);
  });

  it('keeps only listed names in each scope', () => {
    expect(
      applyUseCrossDashboardVariables(globalsAndFolder, { global: ['env'], folder: ['cluster'] }).map(
        (v) => v.spec.name
      )
    ).toEqual(['env', 'cluster']);
  });

  it('keeps a folder variable whose name was selected as global after scope reclassification', () => {
    // mergePredefinedVariables drops the global when a folder var reuses the name.
    const shadowed = [makeVar('env', 'folder'), makeVar('cluster', 'folder')];
    expect(
      applyUseCrossDashboardVariables(shadowed, { global: ['env'], folder: 'none' }).map((v) => v.spec.name)
    ).toEqual(['env']);
  });

  it('does not treat global all as opting in folder-only names', () => {
    const shadowed = [makeVar('env', 'folder'), makeVar('cluster', 'folder')];
    expect(
      applyUseCrossDashboardVariables(shadowed, { global: 'all', folder: 'none' }).map((v) => v.spec.name)
    ).toEqual([]);
  });
});

describe('resolvePredefinedVariablesForDashboard', () => {
  it('injects none when annotation is absent', () => {
    expect(resolvePredefinedVariablesForDashboard(globalsAndFolder, {})).toEqual([]);
  });

  it('injects all when both scopes are all', () => {
    expect(
      resolvePredefinedVariablesForDashboard(globalsAndFolder, {
        annotations: {
          [AnnoKeyUseCrossDashboardVariables]: '{"global":"all","folder":"all"}',
        },
      }).map((v) => v.spec.name)
    ).toEqual(['region', 'env', 'cluster']);
  });

  it('injects folder vars when only folder is all', () => {
    expect(
      resolvePredefinedVariablesForDashboard(globalsAndFolder, {
        annotations: {
          [AnnoKeyUseCrossDashboardVariables]: '{"global":"none","folder":"all"}',
        },
      }).map((v) => v.spec.name)
    ).toEqual(['cluster']);
  });

  it('injects listed names only', () => {
    expect(
      resolvePredefinedVariablesForDashboard(globalsAndFolder, {
        annotations: {
          [AnnoKeyUseCrossDashboardVariables]: '{"global":["region"],"folder":"none"}',
        },
      }).map((v) => v.spec.name)
    ).toEqual(['region']);
  });

  describe('datasource variable references', () => {
    const select = (variables: VariableKind[], selection: string) =>
      resolvePredefinedVariablesForDashboard(variables, {
        annotations: { [AnnoKeyUseCrossDashboardVariables]: selection },
      }).map((v) => v.spec.name);

    it.each(['${ds}', '$ds', '[[ds]]'])('pulls in the global datasource variable referenced as %s', (ref) => {
      const variables = [makeDatasourceVar('ds', 'global'), makeQueryVar('labels', ref, 'global')];

      expect(select(variables, '{"global":["labels"],"folder":"none"}')).toEqual(['ds', 'labels']);
    });

    it('pulls in a global datasource variable for a selected folder query variable', () => {
      const variables = [makeDatasourceVar('ds', 'global'), makeQueryVar('labels', '${ds}', 'folder')];

      expect(select(variables, '{"global":"none","folder":["labels"]}')).toEqual(['ds', 'labels']);
    });

    it('ignores a concrete datasource uid and references to unknown variables', () => {
      const variables = [
        makeDatasourceVar('ds', 'global'),
        makeQueryVar('byUid', 'prom-uid', 'global'),
        makeQueryVar('byMissing', '${missing}', 'global'),
      ];

      expect(select(variables, '{"global":["byUid","byMissing"],"folder":"none"}')).toEqual(['byUid', 'byMissing']);
    });

    it('skips dependencies of a shadowed variable and shadowed dependencies', () => {
      const variables = [makeDatasourceVar('ds', 'global'), makeQueryVar('labels', '${ds}', 'folder')];
      const resolve = (localVariableNames: string[]) =>
        resolvePredefinedVariablesForDashboard(variables, {
          annotations: { [AnnoKeyUseCrossDashboardVariables]: '{"global":"none","folder":["labels"]}' },
          localVariableNames,
        }).map((v) => v.spec.name);

      expect(resolve(['labels'])).toEqual([]);
      expect(resolve(['ds'])).toEqual(['labels']);
    });

    it('terminates on a self-reference', () => {
      const variables = [makeQueryVar('loop', '${loop}', 'global')];

      expect(select(variables, '{"global":["loop"],"folder":"none"}')).toEqual(['loop']);
    });
  });
});

describe('getPredefinedVariableDependents', () => {
  const ds = makeDatasourceVar('ds', 'global');
  const labels = makeQueryVar('labels', '${ds}', 'folder');
  const pods = makeQueryVar('pods', '${ds}', 'folder');
  const variables = [ds, labels, pods];

  it('maps an implicitly injected variable to every selected variable that requires it', () => {
    const dependents = getPredefinedVariableDependents(variables, { global: 'none', folder: ['pods', 'labels'] });

    expect([...dependents]).toEqual([[ds, ['labels', 'pods']]]);
  });

  it('still reports a dependency that is also selected explicitly, so it stays locked', () => {
    const dependents = getPredefinedVariableDependents(variables, { global: ['ds'], folder: ['labels'] });

    expect([...dependents]).toEqual([[ds, ['labels']]]);
  });

  it('skips predefined variables shadowed by dashboard variables', () => {
    expect(getPredefinedVariableDependents(variables, { global: 'none', folder: ['labels'] }, ['labels']).size).toBe(0);
    expect(getPredefinedVariableDependents(variables, { global: 'none', folder: ['labels'] }, ['ds']).size).toBe(0);
  });

  it('reports nothing when the dashboard has not opted in', () => {
    expect(getPredefinedVariableDependents(variables, undefined).size).toBe(0);
  });
});

describe('withDependenciesSelected', () => {
  const ds = makeDatasourceVar('ds', 'global');
  const labels = makeQueryVar('labels', '${ds}', 'folder');
  const variables = [ds, labels];

  it('adds a datasource dependency to its own scope', () => {
    expect(withDependenciesSelected({ global: 'none', folder: ['labels'] }, variables)).toEqual({
      global: ['ds'],
      folder: ['labels'],
    });
  });

  it('keeps the dependency once the variable that needed it is unchecked', () => {
    const pinned = withDependenciesSelected({ global: 'none', folder: ['labels'] }, variables);
    const unchecked = toggleSelectionName(pinned, 'folder', 'labels', false, ['labels']);

    expect(
      resolvePredefinedVariablesForDashboard(variables, {
        annotations: { [AnnoKeyUseCrossDashboardVariables]: serializeUseCrossDashboardVariables(unchecked) },
      }).map((v) => v.spec.name)
    ).toEqual(['ds']);
  });

  it('leaves the selection alone when the dependency is shadowed by a dashboard variable', () => {
    const selection = { global: 'none' as const, folder: ['labels'] };

    expect(withDependenciesSelected(selection, variables, ['ds'])).toEqual(selection);
  });
});

describe('mayInjectAnyPredefinedVariables', () => {
  it('is false for absent annotation', () => {
    expect(mayInjectAnyPredefinedVariables({})).toBe(false);
  });

  it('is true when a scope is all', () => {
    expect(
      mayInjectAnyPredefinedVariables({
        annotations: {
          [AnnoKeyUseCrossDashboardVariables]: '{"global":"all","folder":"none"}',
        },
      })
    ).toBe(true);
  });

  it('is true for a non-empty name list', () => {
    expect(
      mayInjectAnyPredefinedVariables({
        annotations: {
          [AnnoKeyUseCrossDashboardVariables]: '{"global":["env"],"folder":"none"}',
        },
      })
    ).toBe(true);
  });

  it('is false when both scopes are none', () => {
    expect(
      mayInjectAnyPredefinedVariables({
        annotations: {
          [AnnoKeyUseCrossDashboardVariables]: '{"global":"none","folder":"none"}',
        },
      })
    ).toBe(false);
  });
});

describe('getGlobalVariablesMode', () => {
  it('maps missing selection and both-none to none, and both-all to all', () => {
    expect(getGlobalVariablesMode(undefined)).toBe('none');
    expect(getGlobalVariablesMode({ global: 'none', folder: 'none' })).toBe('none');
    expect(getGlobalVariablesMode({ global: 'all', folder: 'all' })).toBe('all');
  });

  it('maps a single all scope to that coarse mode', () => {
    expect(getGlobalVariablesMode({ global: 'all', folder: 'none' })).toBe('global');
    expect(getGlobalVariablesMode({ global: 'none', folder: 'all' })).toBe('folder');
  });

  it('returns undefined for name lists or mixed combinations', () => {
    expect(getGlobalVariablesMode({ global: ['env'], folder: 'none' })).toBeUndefined();
    expect(getGlobalVariablesMode({ global: 'all', folder: ['cluster'] })).toBeUndefined();
  });
});

describe('toggleScopeName', () => {
  const allNames = ['region', 'env'];

  it('adds a name to none as a name array', () => {
    expect(toggleScopeName('none', 'env', true, allNames)).toEqual(['env']);
  });

  it('adds a name without promoting a complete list to all', () => {
    expect(toggleScopeName(['region'], 'env', true, allNames)).toEqual(['region', 'env']);
  });

  it('unchecking from all writes the remaining names', () => {
    expect(toggleScopeName('all', 'env', false, allNames)).toEqual(['region']);
  });

  it('unchecking the last name writes none', () => {
    expect(toggleScopeName(['env'], 'env', false, allNames)).toBe('none');
  });
});

describe('isScopeNameSelected', () => {
  it('selects every name for all and none for none', () => {
    expect(isScopeNameSelected('all', 'env')).toBe(true);
    expect(isScopeNameSelected('none', 'env')).toBe(false);
    expect(isScopeNameSelected(['env'], 'env')).toBe(true);
    expect(isScopeNameSelected(['env'], 'region')).toBe(false);
  });
});

describe('isPredefinedNameSelected', () => {
  it('selects a folder name that is listed only under global', () => {
    expect(isPredefinedNameSelected({ global: ['env'], folder: 'none' }, 'folder', 'env')).toBe(true);
    expect(isPredefinedNameSelected({ global: ['env'], folder: 'none' }, 'folder', 'cluster')).toBe(false);
  });

  it('does not treat the other scope all as a name match', () => {
    expect(isPredefinedNameSelected({ global: 'all', folder: 'none' }, 'folder', 'env')).toBe(false);
  });
});

describe('setScopeAll', () => {
  it('writes all when checked and none when unchecked', () => {
    expect(setScopeAll(true)).toBe('all');
    expect(setScopeAll(false)).toBe('none');
  });
});

describe('setShownScopeNames', () => {
  it('adds shown names without upgrading to all when hidden names remain', () => {
    expect(
      setShownScopeNames({ global: 'none', folder: 'none' }, 'global', ['service'], ['env', 'service'], true)
    ).toEqual({ global: ['service'], folder: 'none' });
  });

  it('upgrades to all when the shown names cover the scope', () => {
    expect(
      setShownScopeNames({ global: ['env'], folder: 'none' }, 'global', ['service'], ['env', 'service'], true)
    ).toEqual({ global: 'all', folder: 'none' });
  });

  it('leaves all in place when unchecking hides some names in the scope', () => {
    expect(
      setShownScopeNames({ global: 'all', folder: ['service'] }, 'global', ['service'], ['env', 'service'], false)
    ).toEqual({ global: 'all', folder: ['service'] });
  });

  it('clears all when every name in the scope is shown', () => {
    expect(setShownScopeNames({ global: 'all', folder: 'none' }, 'global', ['service'], ['service'], false)).toEqual({
      global: 'none',
      folder: 'none',
    });
  });

  it('drops unchecked shown names from the other scope', () => {
    expect(
      setShownScopeNames(
        { global: ['service', 'env'], folder: ['service'] },
        'global',
        ['service'],
        ['env', 'service'],
        false
      )
    ).toEqual({ global: ['env'], folder: 'none' });
  });

  it('drops a same-named filter from the other scope when this scope lists none', () => {
    expect(
      setShownScopeNames({ global: 'none', folder: ['service'] }, 'global', ['service'], ['service'], false)
    ).toEqual({ global: 'none', folder: 'none' });
  });
});

describe('toggleSelectionName', () => {
  const allNames = ['env', 'cluster'];

  it('adds a name to the listed scope', () => {
    expect(toggleSelectionName({ global: 'none', folder: 'none' }, 'folder', 'env', true, allNames)).toEqual({
      global: 'none',
      folder: ['env'],
    });
  });

  it('drops the name from both scopes on uncheck', () => {
    expect(
      toggleSelectionName({ global: ['env', 'region'], folder: 'none' }, 'folder', 'env', false, allNames)
    ).toEqual({
      global: ['region'],
      folder: 'none',
    });
  });
});

describe('countPredefinedVariableOrigins', () => {
  it('counts global and folder origins', () => {
    expect(countPredefinedVariableOrigins(globalsAndFolder)).toEqual({
      global_count: 2,
      folder_count: 1,
      total_count: 3,
    });
  });

  it('returns zeros for an empty list', () => {
    expect(countPredefinedVariableOrigins([])).toEqual({
      global_count: 0,
      folder_count: 0,
      total_count: 0,
    });
  });
});

describe('saved predefined variable values', () => {
  const globalProd = { origin: 'global' as const, text: 'prod', value: 'prod' };
  const folderProd = { origin: 'folder' as const, folderUid: 'folder-1', text: 'prod', value: 'prod' };

  function annotation(value: unknown) {
    return { [AnnoKeyUseCrossDashboardVariables]: JSON.stringify(value) };
  }

  function withCurrent(variable: VariableKind, value: string): VariableKind {
    if (variable.kind !== 'CustomVariable') {
      throw new Error('expected a custom variable');
    }
    return { ...variable, spec: { ...variable.spec, current: { text: value, value } } };
  }

  it('parses values and drops malformed entries without dropping the opt-in', () => {
    const parsed = parseUseCrossDashboardVariables(
      annotation({
        global: 'all',
        folder: 'none',
        values: {
          env: globalProd,
          missingFolderUid: { origin: 'folder', text: 'a', value: 'a' },
          badValue: { origin: 'global', text: 'a', value: 1 },
          unknownOrigin: { origin: 'org', text: 'a', value: 'a' },
        },
      })
    );

    expect(parsed).toEqual({ global: 'all', folder: 'none', values: { env: globalProd } });
  });

  it('serializes values sorted by name and only for selected variables', () => {
    const serialized = serializeUseCrossDashboardVariables({
      global: ['region', 'env'],
      folder: 'none',
      values: {
        region: { value: 'eu', text: 'eu', origin: 'global' },
        env: globalProd,
        dropped: { origin: 'global', text: 'x', value: 'x' },
      },
    });

    expect(serialized).toBe(
      '{"global":["env","region"],"folder":"none","values":{"env":{"origin":"global","text":"prod","value":"prod"},"region":{"origin":"global","text":"eu","value":"eu"}}}'
    );
  });

  it('omits values when none are left', () => {
    expect(serializeUseCrossDashboardVariables({ global: 'all', folder: 'none', values: {} })).toBe(
      '{"global":"all","folder":"none"}'
    );
  });

  it('keeps values for remaining names when one is unchecked', () => {
    const next = toggleSelectionName(
      {
        global: ['env', 'region'],
        folder: 'none',
        values: { env: globalProd, region: { ...globalProd, value: 'eu' } },
      },
      'global',
      'env',
      false,
      ['env', 'region']
    );

    expect(next).toEqual({ global: ['region'], folder: 'none', values: { region: { ...globalProd, value: 'eu' } } });
  });

  it('keeps values when the shown names are unchecked from a list', () => {
    const next = setShownScopeNames(
      { global: ['env', 'region'], folder: 'none', values: { env: globalProd } },
      'global',
      ['region'],
      ['env', 'region'],
      false
    );

    expect(next).toEqual({ global: ['env'], folder: 'none', values: { env: globalProd } });
  });

  it('applies a saved value and records the definition default on the origin', () => {
    const [variable] = resolvePredefinedVariablesForDashboard([withCurrent(makeVar('env', 'global'), 'dev')], {
      annotations: annotation({ global: 'all', folder: 'none', values: { env: globalProd } }),
    });

    expect(variable.spec).toMatchObject({
      current: { text: 'prod', value: 'prod' },
      origin: { type: 'global', defaultCurrent: { text: 'dev', value: 'dev' } },
    });
  });

  it('records the query as the default of a Text variable with an empty current', () => {
    const text: VariableKind = {
      kind: 'TextVariable',
      spec: { ...defaultTextVariableSpec(), name: 'host', query: 'web-1', origin: makeOrigin('global') },
    };
    const [variable] = resolvePredefinedVariablesForDashboard([text], {
      annotations: annotation({ global: 'all', folder: 'none' }),
    });

    expect(variable.spec.origin).toMatchObject({ defaultCurrent: { text: 'web-1', value: 'web-1' } });
  });

  it('records the first interval as the default of an Interval variable with an empty current', () => {
    const interval: VariableKind = {
      kind: 'IntervalVariable',
      spec: { ...defaultIntervalVariableSpec(), name: 'step', query: '5m,1h', origin: makeOrigin('global') },
    };
    const [variable] = resolvePredefinedVariablesForDashboard([interval], {
      annotations: annotation({ global: 'all', folder: 'none' }),
    });

    expect(variable.spec.origin).toMatchObject({ defaultCurrent: { text: '5m', value: '5m' } });
  });

  it('ignores a value saved for the global variable once a folder variable shadows it', () => {
    const [variable] = resolvePredefinedVariablesForDashboard([withCurrent(makeVar('env', 'folder'), 'dev')], {
      annotations: annotation({ global: 'all', folder: 'all', values: { env: globalProd } }),
    });

    expect(variable.spec).toMatchObject({ current: { text: 'dev', value: 'dev' } });
  });

  it('ignores a folder value saved in another folder', () => {
    const [variable] = resolvePredefinedVariablesForDashboard([withCurrent(makeVar('env', 'folder'), 'dev')], {
      annotations: annotation({
        global: 'none',
        folder: 'all',
        values: { env: { ...folderProd, folderUid: 'other-folder' } },
      }),
    });

    expect(variable.spec).toMatchObject({ current: { text: 'dev', value: 'dev' } });
  });

  it('applies a folder value saved in the same folder', () => {
    const [variable] = resolvePredefinedVariablesForDashboard([withCurrent(makeVar('env', 'folder'), 'dev')], {
      annotations: annotation({ global: 'none', folder: 'all', values: { env: folderProd } }),
    });

    expect(variable.spec).toMatchObject({ current: { text: 'prod', value: 'prod' } });
  });
});
