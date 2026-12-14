import { type AdHocVariableFilter, type AdHocVariableModel } from '@grafana/data';
import { type Dashboard, type VariableModel } from '@grafana/schema';
import {
  type Spec as DashboardV2Spec,
  type RowsLayoutRowKind,
  type VariableKind,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';

import { adHocVariableFiltersEqual, getRawDashboardChanges, getRawDashboardV2Changes } from './getDashboardChanges';

describe('adHocVariableFiltersEqual', () => {
  it('should compare empty filters', () => {
    expect(adHocVariableFiltersEqual([], [])).toBeTruthy();
  });

  it('should compare different length filter arrays', () => {
    expect(adHocVariableFiltersEqual([], [{ value: '', key: '', operator: '' }])).toBeFalsy();
  });

  it('should compare equal filter arrays', () => {
    expect(
      adHocVariableFiltersEqual(
        [{ value: 'asd', key: 'qwe', operator: 'wer' }],
        [{ value: 'asd', key: 'qwe', operator: 'wer' }]
      )
    ).toBeTruthy();
  });

  it('should compare different filter arrays where operator differs', () => {
    expect(
      adHocVariableFiltersEqual(
        [{ value: 'asd', key: 'qwe', operator: 'wer' }],
        [{ value: 'asd', key: 'qwe', operator: 'weee' }]
      )
    ).toBeFalsy();
  });

  it('should compare different filter arrays where key differs', () => {
    expect(
      adHocVariableFiltersEqual(
        [{ value: 'asd', key: 'qwe', operator: 'wer' }],
        [{ value: 'asd', key: 'qwer', operator: 'wer' }]
      )
    ).toBeFalsy();
  });

  it('should compare different filter arrays where value differs', () => {
    expect(
      adHocVariableFiltersEqual(
        [{ value: 'asd', key: 'qwe', operator: 'wer' }],
        [{ value: 'asdio', key: 'qwe', operator: 'wer' }]
      )
    ).toBeFalsy();
  });

  describe('when filter property is undefined or empty', () => {
    it('should compare two adhoc variables where both are missing the filter property and return true', () => {
      expect(adHocVariableFiltersEqual(undefined, undefined)).toBeTruthy();
    });

    it('should compare undefined filters with empty array and return true', () => {
      expect(adHocVariableFiltersEqual(undefined, [])).toBeTruthy();
      expect(adHocVariableFiltersEqual([], undefined)).toBeTruthy();
    });

    it('should compare two adhoc variables where one is undefined and the other has filters and return false', () => {
      expect(adHocVariableFiltersEqual(undefined, [{ value: 'asdio', key: 'qwe', operator: 'wer' }])).toBeFalsy();
      expect(adHocVariableFiltersEqual([], [{ value: 'asdio', key: 'qwe', operator: 'wer' }])).toBeFalsy();
    });
  });
});

describe('getDashboardChanges', () => {
  const initial: Dashboard = {
    id: 1,
    title: 'Dashboard 1',
    time: {
      from: 'now-7d',
      to: 'now',
    },
    refresh: '1h',
    version: 1,
    schemaVersion: 1,
    templating: {
      list: [
        {
          name: 'var1',
          type: 'query',
          query: 'query1',
          current: {
            value: 'value1',
            text: 'text1',
          },
          options: [],
        },
      ],
    },
  };

  it('should return the correct result when no changes', () => {
    const changed = { ...initial };

    const expectedChanges = {
      initialSaveModel: {
        ...initial,
      },
      changedSaveModel: {
        ...changed,
      },
      diffs: {},
      diffCount: 0,
      hasChanges: false,
      hasTimeChanges: false,
      hasVariableValueChanges: false,
      hasRefreshChange: false,
    };

    const result = getRawDashboardChanges(initial, changed, false, false, false);

    expect(result).toEqual(expectedChanges);
  });

  it('should return the correct result when the time changes but they are not preserved', () => {
    const changed = {
      ...initial,
      time: {
        from: 'now-1d',
        to: 'now',
      },
    };

    const expectedChanges = {
      initialSaveModel: {
        ...initial,
      },
      changedSaveModel: {
        ...initial,
      },
      diffs: {},
      diffCount: 0,
      hasChanges: false,
      hasTimeChanges: true,
      hasVariableValueChanges: false,
      hasRefreshChange: false,
    };

    const result = getRawDashboardChanges(initial, changed, false, false, false);

    expect(result).toEqual(expectedChanges);
  });

  it('should return the correct result when the time changes and they are preserved', () => {
    const changed = {
      ...initial,
      time: {
        from: 'now-1d',
        to: 'now',
      },
    };

    const expectedChanges = {
      initialSaveModel: {
        ...initial,
      },
      changedSaveModel: {
        ...changed,
      },
      diffs: {
        time: [
          {
            endLineNumber: expect.any(Number),
            op: 'replace',
            originalValue: 'now-7d',
            path: ['time', 'from'],
            startLineNumber: expect.any(Number),
            value: 'now-1d',
          },
        ],
      },
      diffCount: 1,
      hasChanges: true,
      hasTimeChanges: true,
      hasVariableValueChanges: false,
      hasRefreshChange: false,
    };

    const result = getRawDashboardChanges(initial, changed, true, false, false);

    expect(result).toEqual(expectedChanges);
  });

  it('should return the correct result when the refresh changes but it is not preserved', () => {
    const changed = {
      ...initial,
      refresh: '2h',
    };

    const expectedChanges = {
      initialSaveModel: {
        ...initial,
      },
      changedSaveModel: {
        ...initial,
      },
      diffs: {},
      diffCount: 0,
      hasChanges: false,
      hasTimeChanges: false,
      hasVariableValueChanges: false,
      hasRefreshChange: true,
    };

    const result = getRawDashboardChanges(initial, changed, false, false, false);

    expect(result).toEqual(expectedChanges);
  });

  it('should return the correct result when the refresh changes and it is preserved', () => {
    const changed = {
      ...initial,
      refresh: '2h',
    };

    const expectedChanges = {
      initialSaveModel: {
        ...initial,
      },
      changedSaveModel: {
        ...changed,
      },
      diffs: {
        refresh: [
          {
            endLineNumber: expect.any(Number),
            op: 'replace',
            originalValue: '1h',
            path: ['refresh'],
            startLineNumber: expect.any(Number),
            value: '2h',
          },
        ],
      },
      diffCount: 1,
      hasChanges: true,
      hasTimeChanges: false,
      hasVariableValueChanges: false,
      hasRefreshChange: true,
    };

    const result = getRawDashboardChanges(initial, changed, false, false, true);

    expect(result).toEqual(expectedChanges);
  });

  it('should return the correct result when the variable value changes but it is not preserved', () => {
    const changed = {
      ...initial,
      templating: {
        list: [
          {
            name: 'var1',
            type: 'query',
            query: 'query1',
            current: {
              value: 'value2',
              text: 'text1',
            },
            options: [],
          },
        ],
      },
    } as Dashboard;

    const expectedChanges = {
      initialSaveModel: {
        ...initial,
      },
      changedSaveModel: {
        ...initial,
      },
      diffs: {},
      diffCount: 0,
      hasChanges: false,
      hasTimeChanges: false,
      hasVariableValueChanges: true,
      hasRefreshChange: false,
    };

    const result = getRawDashboardChanges(initial, changed, false, false, false);

    expect(result).toEqual(expectedChanges);
  });

  it('should not see any changes on modified textbox var when we do not update variable values', () => {
    const newDashboard: Dashboard = {
      ...initial,
      templating: {
        list: [
          {
            name: 'var1',
            type: 'textbox',
            query: '',
            current: {
              value: 'value1',
              text: 'text1',
            },
            options: [],
          },
        ],
      },
    };

    const changedDashboard: Dashboard = {
      ...newDashboard,
      templating: {
        list: [
          {
            name: 'var1',
            type: 'textbox',
            query: 'query',
            current: {
              value: 'value1',
              text: 'text1',
            },
            options: [],
          },
        ],
      },
    };

    const expectedChanges = {
      initialSaveModel: {
        ...newDashboard,
      },
      changedSaveModel: {
        ...changedDashboard,
      },
      diffs: {},
      diffCount: 0,
      hasChanges: false,
      hasTimeChanges: false,
      hasVariableValueChanges: false,
      hasRefreshChange: false,
    };

    const result = getRawDashboardChanges(newDashboard, changedDashboard, false, false, false);

    expect(result).toEqual(expectedChanges);
  });

  it('should return the correct result when the variable value changes', () => {
    const changed = {
      ...initial,
      templating: {
        list: [
          {
            name: 'var1',
            type: 'query',
            query: 'query1',
            current: {
              value: 'value2',
              text: 'text1',
            },
            options: [],
          },
        ],
      },
    } as Dashboard;

    const expectedChanges = {
      initialSaveModel: {
        ...initial,
      },
      changedSaveModel: {
        ...changed,
      },
      diffs: {
        templating: [
          {
            endLineNumber: 17,
            op: 'replace',
            originalValue: 'value1',
            path: ['templating', 'list', '0', 'current', 'value'],
            startLineNumber: 17,
            value: 'value2',
          },
        ],
      },
      diffCount: 1,
      hasChanges: true,
      hasTimeChanges: false,
      hasVariableValueChanges: true,
      hasRefreshChange: false,
    };

    const result = getRawDashboardChanges(initial, changed, false, true, false);

    expect(result).toEqual(expectedChanges);
  });
});

describe('getDashboardChanges with origin filters', () => {
  const makeDashboardWithAdhoc = (filters: AdHocVariableFilter[]): Dashboard => {
    return {
      id: 1,
      title: 'Dashboard',
      time: { from: 'now-7d', to: 'now' },
      refresh: '1h',
      version: 1,
      schemaVersion: 1,
      templating: {
        list: [{ name: 'adhoc0', type: 'adhoc', filters } as unknown as VariableModel],
      },
    };
  };

  it('should not report variable value changes when only origin filters differ', () => {
    const initial = makeDashboardWithAdhoc([]);
    const changed = makeDashboardWithAdhoc([{ key: 'host', operator: '=', value: 'localhost', origin: 'dashboard' }]);

    const result = getRawDashboardChanges(initial, changed, false, false, false);

    expect(result.hasVariableValueChanges).toBe(false);
  });

  it('should report variable value changes when runtime filters differ', () => {
    const initial = makeDashboardWithAdhoc([]);
    const changed = makeDashboardWithAdhoc([{ key: 'host', operator: '=', value: 'localhost' }]);

    const result = getRawDashboardChanges(initial, changed, false, false, false);

    expect(result.hasVariableValueChanges).toBe(true);
  });

  it('should keep both origin and runtime filters when saveVariables is true', () => {
    const initial = makeDashboardWithAdhoc([]);
    const changed = makeDashboardWithAdhoc([
      { key: 'host', operator: '=', value: 'localhost', origin: 'dashboard' },
      { key: 'env', operator: '=', value: 'prod' },
    ]);

    getRawDashboardChanges(initial, changed, false, true, false);

    const savedFilters = (changed.templating!.list![0] as AdHocVariableModel).filters;
    expect(savedFilters).toEqual([
      { key: 'host', operator: '=', value: 'localhost', origin: 'dashboard' },
      { key: 'env', operator: '=', value: 'prod' },
    ]);
  });

  it('should preserve origin filters and restore runtime filters when saveVariables is false', () => {
    const initial = makeDashboardWithAdhoc([{ key: 'env', operator: '=', value: 'prod' }]);
    const changed = makeDashboardWithAdhoc([
      { key: 'host', operator: '=', value: 'localhost', origin: 'dashboard' },
      { key: 'env', operator: '=', value: 'staging' },
    ]);

    getRawDashboardChanges(initial, changed, false, false, false);

    const savedFilters = (changed.templating!.list![0] as AdHocVariableModel).filters;
    expect(savedFilters).toEqual([
      { key: 'host', operator: '=', value: 'localhost', origin: 'dashboard' },
      { key: 'env', operator: '=', value: 'prod' },
    ]);
  });

  it('should detect schema changes when origin filters are added', () => {
    const initial = makeDashboardWithAdhoc([]);
    const changed = makeDashboardWithAdhoc([{ key: 'host', operator: '=', value: 'localhost', origin: 'dashboard' }]);

    const result = getRawDashboardChanges(initial, changed, false, false, false);

    expect(result.hasVariableValueChanges).toBe(false);
    expect(result.hasChanges).toBe(true);
  });

  it('should detect schema changes when origin filters are removed', () => {
    const initial = makeDashboardWithAdhoc([{ key: 'host', operator: '=', value: 'localhost', origin: 'dashboard' }]);
    const changed = makeDashboardWithAdhoc([]);

    const result = getRawDashboardChanges(initial, changed, false, false, false);

    expect(result.hasVariableValueChanges).toBe(false);
    expect(result.hasChanges).toBe(true);
  });
});

describe('getRawDashboardV2Changes - section variables', () => {
  const makeSectionVariable = (value: string): VariableKind => ({
    kind: 'CustomVariable',
    spec: {
      name: 'env',
      label: 'Environment',
      query: 'dev,prod',
      current: { text: value, value },
      options: [{ text: value, value, selected: true }],
      multi: false,
      includeAll: false,
      hide: 'dontHide',
      skipUrlSync: false,
      allowCustomValue: false,
    },
  });

  const getCurrentValue = (variables?: VariableKind[]): string | undefined => {
    const v = variables?.[0];
    if (v?.kind === 'CustomVariable') {
      return v.spec.current?.value?.toString();
    }
    return undefined;
  };

  const makeV2Dashboard = (sectionValue: string): DashboardV2Spec => ({
    title: 'Dashboard V2',
    description: '',
    cursorSync: 'Crosshair',
    editable: true,
    links: [],
    tags: [],
    preload: false,
    liveNow: false,
    timeSettings: {
      from: 'now-6h',
      to: 'now',
      autoRefresh: '5m',
      autoRefreshIntervals: [],
      hideTimepicker: false,
      fiscalYearStartMonth: 0,
    },
    variables: [],
    elements: {},
    annotations: [],
    layout: {
      kind: 'RowsLayout',
      spec: {
        rows: [
          {
            kind: 'RowsLayoutRow',
            spec: {
              title: 'Row with vars',
              collapse: false,
              layout: { kind: 'GridLayout', spec: { items: [] } },
              variables: [makeSectionVariable(sectionValue)],
            },
          },
        ],
      },
    },
  });

  it('restores section variable defaults when saveVariables is false', () => {
    const initial = makeV2Dashboard('dev');
    const changed = makeV2Dashboard('prod');

    const result = getRawDashboardV2Changes(initial, changed, false, false, false);

    const row =
      result.changedSaveModel.layout.kind === 'RowsLayout' ? result.changedSaveModel.layout.spec.rows[0] : undefined;
    expect(getCurrentValue(row?.spec.variables)).toBe('dev');
    expect(result.hasVariableValueChanges).toBe(true);
    expect(result.hasChanges).toBe(false);
  });

  it('persists section variable defaults when saveVariables is true', () => {
    const initial = makeV2Dashboard('dev');
    const changed = makeV2Dashboard('prod');

    const result = getRawDashboardV2Changes(initial, changed, false, true, false);

    const row =
      result.changedSaveModel.layout.kind === 'RowsLayout' ? result.changedSaveModel.layout.spec.rows[0] : undefined;
    expect(getCurrentValue(row?.spec.variables)).toBe('prod');
    expect(result.hasVariableValueChanges).toBe(true);
    expect(result.hasChanges).toBe(true);
  });

  it('restores nested section variable defaults when saveVariables is false', () => {
    const makeNested = (value: string): DashboardV2Spec => ({
      title: 'Nested Dashboard',
      description: '',
      cursorSync: 'Crosshair',
      editable: true,
      links: [],
      tags: [],
      preload: false,
      liveNow: false,
      timeSettings: {
        from: 'now-6h',
        to: 'now',
        autoRefresh: '5m',
        autoRefreshIntervals: [],
        hideTimepicker: false,
        fiscalYearStartMonth: 0,
      },
      variables: [],
      elements: {},
      annotations: [],
      layout: {
        kind: 'TabsLayout',
        spec: {
          tabs: [
            {
              kind: 'TabsLayoutTab',
              spec: {
                title: 'Main',
                layout: {
                  kind: 'RowsLayout',
                  spec: {
                    rows: [
                      {
                        kind: 'RowsLayoutRow',
                        spec: {
                          title: 'Nested Row',
                          collapse: false,
                          layout: { kind: 'GridLayout', spec: { items: [] } },
                          variables: [makeSectionVariable(value)],
                        },
                      },
                    ],
                  },
                },
              },
            },
          ],
        },
      },
    });

    const initial = makeNested('dev');
    const changed = makeNested('prod');

    const result = getRawDashboardV2Changes(initial, changed, false, false, false);
    const tab =
      result.changedSaveModel.layout.kind === 'TabsLayout' ? result.changedSaveModel.layout.spec.tabs[0] : undefined;
    const row = tab?.spec.layout.kind === 'RowsLayout' ? tab.spec.layout.spec.rows[0] : undefined;

    expect(getCurrentValue(row?.spec.variables)).toBe('dev');
    expect(result.hasVariableValueChanges).toBe(true);
    expect(result.hasChanges).toBe(false);
  });
});

describe('getRawDashboardV2Changes - custom variable query persistence', () => {
  const makeV2Dashboard = ({
    query,
    currentValue,
    currentText = currentValue,
    valuesFormat = 'csv',
    includeAll = false,
  }: {
    query: string;
    currentValue: string | string[];
    currentText?: string | string[];
    valuesFormat?: 'csv' | 'json';
    includeAll?: boolean;
  }): DashboardV2Spec => ({
    title: 'Dashboard V2',
    description: '',
    cursorSync: 'Crosshair',
    editable: true,
    links: [],
    tags: [],
    preload: false,
    liveNow: false,
    timeSettings: {
      from: 'now-6h',
      to: 'now',
      autoRefresh: '5m',
      autoRefreshIntervals: [],
      hideTimepicker: false,
      fiscalYearStartMonth: 0,
    },
    variables: [
      {
        kind: 'CustomVariable',
        spec: {
          name: 'custom0',
          query,
          current: { text: currentText, value: currentValue },
          options: [],
          multi: Array.isArray(currentValue),
          includeAll,
          hide: 'dontHide',
          skipUrlSync: false,
          allowCustomValue: true,
          valuesFormat,
        },
      },
    ],
    elements: {},
    annotations: [],
    layout: {
      kind: 'GridLayout',
      spec: { items: [] },
    },
  });

  it('appends current value to CustomVariable query when saving variable defaults', () => {
    const initial = makeV2Dashboard({ query: 'custom0', currentValue: 'foo' });
    const changed = makeV2Dashboard({ query: 'custom0', currentValue: 'bar' });

    const result = getRawDashboardV2Changes(initial, changed, false, true, false);
    const variable = result.changedSaveModel.variables?.[0];

    expect(variable?.kind).toBe('CustomVariable');
    if (variable?.kind === 'CustomVariable') {
      expect(variable.spec.current?.value).toBe('bar');
      expect(variable.spec.query).toBe('custom0,bar');
    }
  });

  it('preserves CSV label : value when appending a labeled current selection', () => {
    const initial = makeV2Dashboard({ query: 'Prod : prod', currentValue: 'prod', currentText: 'Prod' });
    const changed = makeV2Dashboard({
      query: 'Prod : prod',
      currentValue: 'staging',
      currentText: 'Staging',
    });

    const result = getRawDashboardV2Changes(initial, changed, false, true, false);
    const variable = result.changedSaveModel.variables?.[0];

    expect(variable?.kind).toBe('CustomVariable');
    if (variable?.kind === 'CustomVariable') {
      expect(variable.spec.query).toBe('Prod : prod,Staging : staging');
    }
  });

  it('does not rewrite a malformed JSON query when saving variable defaults', () => {
    const malformedQuery = '[{invalid json';
    const initial = makeV2Dashboard({
      query: malformedQuery,
      currentValue: 'foo',
      valuesFormat: 'json',
    });
    const changed = makeV2Dashboard({
      query: malformedQuery,
      currentValue: 'bar',
      valuesFormat: 'json',
    });

    const result = getRawDashboardV2Changes(initial, changed, false, true, false);
    const variable = result.changedSaveModel.variables?.[0];

    expect(variable?.kind).toBe('CustomVariable');
    if (variable?.kind === 'CustomVariable') {
      expect(variable.spec.current?.value).toBe('bar');
      expect(variable.spec.query).toBe(malformedQuery);
    }
  });

  it('does not rewrite a JSON query when the current value is already present', () => {
    // Non-canonical formatting + an extra field that parse/map would drop.
    const formattedQuery = '[\n  { "text": "Foo", "value": "foo", "selected": true }\n]';
    const initial = makeV2Dashboard({
      query: formattedQuery,
      currentValue: 'bar',
      valuesFormat: 'json',
    });
    const changed = makeV2Dashboard({
      query: formattedQuery,
      currentValue: 'foo',
      currentText: 'Foo',
      valuesFormat: 'json',
    });

    const result = getRawDashboardV2Changes(initial, changed, false, true, false);
    const variable = result.changedSaveModel.variables?.[0];

    expect(variable?.kind).toBe('CustomVariable');
    if (variable?.kind === 'CustomVariable') {
      expect(variable.spec.current?.value).toBe('foo');
      expect(variable.spec.query).toBe(formattedQuery);
    }
  });

  it('appends current value to a JSON CustomVariable query when saving variable defaults', () => {
    const query = '[{"text":"Foo","value":"foo"}]';
    const initial = makeV2Dashboard({
      query,
      currentValue: 'foo',
      valuesFormat: 'json',
    });
    const changed = makeV2Dashboard({
      query,
      currentValue: 'bar',
      currentText: 'Bar',
      valuesFormat: 'json',
    });

    const result = getRawDashboardV2Changes(initial, changed, false, true, false);
    const variable = result.changedSaveModel.variables?.[0];

    expect(variable?.kind).toBe('CustomVariable');
    if (variable?.kind === 'CustomVariable') {
      expect(variable.spec.current?.value).toBe('bar');
      expect(variable.spec.query).toBe('[{"value":"foo","text":"Foo"},{"value":"bar","text":"Bar"}]');
    }
  });

  it('does not append $__all as a literal option when All is selected', () => {
    const initial = makeV2Dashboard({
      query: 'foo,bar',
      currentValue: 'foo',
      includeAll: true,
    });
    const changed = makeV2Dashboard({
      query: 'foo,bar',
      currentValue: '$__all',
      currentText: 'All',
      includeAll: true,
    });

    const result = getRawDashboardV2Changes(initial, changed, false, true, false);
    const variable = result.changedSaveModel.variables?.[0];

    expect(variable?.kind).toBe('CustomVariable');
    if (variable?.kind === 'CustomVariable') {
      expect(variable.spec.current?.value).toBe('$__all');
      expect(variable.spec.query).toBe('foo,bar');
    }
  });
});

describe('getRawDashboardV2Changes - collapse rows', () => {
  type Layout = DashboardV2Spec['layout'];

  const makeRow = (
    title: string,
    spec: Partial<RowsLayoutRowKind['spec']> = {},
    layout: Layout = { kind: 'GridLayout', spec: { items: [] } }
  ): RowsLayoutRowKind => ({
    kind: 'RowsLayoutRow',
    spec: { title, collapse: false, layout, ...spec },
  });

  const rowsLayout = (rows: RowsLayoutRowKind[]): Layout => ({ kind: 'RowsLayout', spec: { rows } });

  const tabsLayout = (layout: Layout): Layout => ({
    kind: 'TabsLayout',
    spec: { tabs: [{ kind: 'TabsLayoutTab', spec: { title: 'tab', layout } }] },
  });

  const makeDashboard = (layout: Layout): DashboardV2Spec => ({
    title: 'Dashboard V2',
    description: '',
    cursorSync: 'Off',
    editable: true,
    links: [],
    tags: [],
    preload: false,
    liveNow: false,
    timeSettings: {
      from: 'now-6h',
      to: 'now',
      autoRefresh: '',
      autoRefreshIntervals: [],
      hideTimepicker: false,
      fiscalYearStartMonth: 0,
    },
    variables: [],
    elements: {},
    annotations: [],
    layout,
  });

  // Same layout on both sides, so any diff comes from collapsing
  const getChanges = (layout: () => Layout, collapseRows?: boolean) =>
    getRawDashboardV2Changes(makeDashboard(layout()), makeDashboard(layout()), false, false, false, collapseRows);

  const getCollapseByTitle = (layout: Layout, result: Record<string, boolean | undefined> = {}) => {
    if (layout.kind === 'RowsLayout') {
      for (const row of layout.spec.rows) {
        result[row.spec.title ?? ''] = row.spec.collapse;
        getCollapseByTitle(row.spec.layout, result);
      }
    }
    if (layout.kind === 'TabsLayout') {
      for (const tab of layout.spec.tabs) {
        getCollapseByTitle(tab.spec.layout, result);
      }
    }
    return result;
  };

  it('collapses every expanded row and reports the change when collapseRows is true', () => {
    const result = getChanges(() => rowsLayout([makeRow('A'), makeRow('B', { collapse: true })]), true);

    expect(getCollapseByTitle(result.changedSaveModel.layout)).toEqual({ A: true, B: true });
    expect(result.diffCount).toBe(1);
    expect(result.hasChanges).toBe(true);
  });

  it('still reports expanded rows after collapsing them', () => {
    const result = getChanges(() => rowsLayout([makeRow('A')]), true);

    expect(getCollapseByTitle(result.changedSaveModel.layout)).toEqual({ A: true });
    expect(result.hasExpandedRows).toBe(true);
  });

  it.each([
    { name: 'false', collapseRows: false },
    { name: 'undefined', collapseRows: undefined },
  ])('leaves rows untouched and reports no change when collapseRows is $name', ({ collapseRows }) => {
    const result = getChanges(() => rowsLayout([makeRow('A'), makeRow('B', { collapse: true })]), collapseRows);

    expect(getCollapseByTitle(result.changedSaveModel.layout)).toEqual({ A: false, B: true });
    expect(result.hasExpandedRows).toBe(true);
    expect(result.hasChanges).toBe(false);
  });

  it('collapses rows nested inside rows and inside tabs', () => {
    const result = getChanges(
      () =>
        rowsLayout([
          makeRow('outer', {}, rowsLayout([makeRow('row in row')])),
          makeRow('tabs holder', {}, tabsLayout(rowsLayout([makeRow('row in tab')]))),
        ]),
      true
    );

    expect(getCollapseByTitle(result.changedSaveModel.layout)).toEqual({
      outer: true,
      'row in row': true,
      'tabs holder': true,
      'row in tab': true,
    });
  });

  it('collapses rows inside a top-level tabs layout', () => {
    const result = getChanges(() => tabsLayout(rowsLayout([makeRow('row in tab')])), true);

    expect(getCollapseByTitle(result.changedSaveModel.layout)).toEqual({ 'row in tab': true });
    expect(result.hasExpandedRows).toBe(true);
  });

  it('does not collapse or count a row with a hidden header', () => {
    const result = getChanges(() => rowsLayout([makeRow('hidden', { hideHeader: true })]), true);

    expect(getCollapseByTitle(result.changedSaveModel.layout)).toEqual({ hidden: false });
    expect(result.hasExpandedRows).toBe(false);
    expect(result.hasChanges).toBe(false);
  });

  it('still collapses rows nested inside a row with a hidden header', () => {
    const result = getChanges(
      () => rowsLayout([makeRow('hidden', { hideHeader: true }, rowsLayout([makeRow('inner')]))]),
      true
    );

    expect(getCollapseByTitle(result.changedSaveModel.layout)).toEqual({ hidden: false, inner: true });
    expect(result.hasExpandedRows).toBe(true);
  });

  it('reports no expanded rows when every row is already collapsed', () => {
    const result = getChanges(() => rowsLayout([makeRow('A', { collapse: true }), makeRow('B', { collapse: true })]));

    expect(result.hasExpandedRows).toBe(false);
  });

  it('reports no expanded rows for a dashboard without rows', () => {
    const result = getChanges(() => ({ kind: 'GridLayout', spec: { items: [] } }), true);

    expect(result.hasExpandedRows).toBe(false);
    expect(result.hasChanges).toBe(false);
  });

  it('treats a row without a collapse flag as expanded', () => {
    const result = getChanges(() => rowsLayout([makeRow('A', { collapse: undefined })]), true);

    expect(getCollapseByTitle(result.changedSaveModel.layout)).toEqual({ A: true });
    expect(result.hasExpandedRows).toBe(true);
  });
});

describe('plugin version bumped by rendering', () => {
  const v1 = (pluginVersion: string, title = 'CPU'): Dashboard => ({
    title: 'Dash',
    schemaVersion: 30,
    panels: [{ id: 1, type: 'timeseries', title, pluginVersion }],
  });

  it('is not an unsaved change on its own', () => {
    const result = getRawDashboardChanges(v1('9.4.0'), v1('13.4.0'), false, false, false);

    expect(result.hasChanges).toBe(false);
    expect(result.diffCount).toBe(0);
  });

  it('still reports a real panel edit', () => {
    const result = getRawDashboardChanges(v1('9.4.0'), v1('13.4.0', 'Memory'), false, false, false);
    const paths = Object.values(result.diffs)
      .flat()
      .map((diff) => diff.path.join('/'));

    expect(result.hasChanges).toBe(true);
    expect(paths).toContain('panels/0/title');
    expect(paths.some((path) => path.endsWith('pluginVersion'))).toBe(false);
  });

  it('is not an unsaved change for a v2 vizConfig version', () => {
    const dashboard = (version: string, title = 'CPU'): DashboardV2Spec => ({
      title: 'Dash',
      description: '',
      cursorSync: 'Off',
      editable: true,
      links: [],
      tags: [],
      preload: false,
      liveNow: false,
      timeSettings: {
        from: 'now-6h',
        to: 'now',
        autoRefresh: '',
        autoRefreshIntervals: [],
        hideTimepicker: false,
        fiscalYearStartMonth: 0,
      },
      variables: [],
      annotations: [],
      layout: { kind: 'GridLayout', spec: { items: [] } },
      elements: {
        panel1: {
          kind: 'Panel',
          spec: {
            id: 1,
            title,
            links: [],
            data: { kind: 'QueryGroup', spec: { queries: [], transformations: [], queryOptions: {} } },
            vizConfig: {
              kind: 'VizConfig',
              group: 'timeseries',
              version,
              spec: { options: {}, fieldConfig: { defaults: {}, overrides: [] } },
            },
          },
        },
      },
    });

    const versionOnly = getRawDashboardV2Changes(dashboard('9.4.0'), dashboard('13.4.0'), false, false, false);
    expect(versionOnly.hasChanges).toBe(false);

    const edited = getRawDashboardV2Changes(dashboard('9.4.0'), dashboard('13.4.0', 'Memory'), false, false, false);
    const paths = Object.values(edited.diffs)
      .flat()
      .map((diff) => diff.path.join('/'));

    expect(edited.hasChanges).toBe(true);
    expect(paths).toContain('elements/panel1/spec/title');
    expect(paths.some((path) => path.endsWith('vizConfig/version'))).toBe(false);
  });
});
