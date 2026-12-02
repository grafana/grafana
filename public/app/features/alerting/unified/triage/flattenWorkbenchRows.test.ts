import { type ExpansionState, flattenWorkbenchRows } from './flattenWorkbenchRows';
import {
  type AlertRuleRow,
  EmptyLabelValue,
  type GenericGroupedRow,
  type LabelValue,
  type WorkbenchRow,
} from './types';

const counts = { firing: 1, pending: 0 };

function rule(ruleUID: string): AlertRuleRow {
  return { type: 'alertRule', metadata: { title: ruleUID, folder: 'folder', ruleUID }, instanceCounts: counts };
}

function group(label: string, value: LabelValue, rows: WorkbenchRow[]): GenericGroupedRow {
  return { type: 'group', metadata: { label, value }, rows, instanceCounts: counts };
}

function instance(pod: string) {
  return { key: `pod=${pod}`, labels: { pod }, series: [] };
}

function expansion(overrides: Partial<ExpansionState> = {}): ExpansionState {
  return { mode: 'default', groups: new Map(), openRules: new Set(), ...overrides };
}

const rows = [group('team', 'a', [rule('r1')]), group('team', EmptyLabelValue, [rule('r2')])];

describe('flattenWorkbenchRows', () => {
  it('opens groups with a value and keeps the "no value" group closed by default', () => {
    const { flatRows } = flattenWorkbenchRows(rows, expansion(), new Map());

    expect(flatRows.map((row) => row.key)).toEqual(['group-team-a', 'group-team-a-alert-r1', 'group-team-<no value>']);
  });

  it('lets a toggled group win over "Collapse all"', () => {
    const { flatRows } = flattenWorkbenchRows(
      rows,
      expansion({ mode: 'collapsed', groups: new Map([['group-team-a', true]]) }),
      new Map()
    );

    expect(flatRows.map((row) => row.key)).toEqual(['group-team-a', 'group-team-a-alert-r1', 'group-team-<no value>']);
  });

  it('shows a loading row for an expanded rule until its instances arrive, then one row per instance', () => {
    const openRules = new Set(['group-team-a-alert-r1']);
    const loading = flattenWorkbenchRows(rows, expansion({ openRules }), new Map());

    expect(loading.flatRows.map((row) => row.type)).toEqual(['group', 'alertRule', 'instancesLoading', 'group']);

    const loaded = flattenWorkbenchRows(
      rows,
      expansion({ openRules }),
      new Map([
        [
          'group-team-a-alert-r1',
          {
            instances: [instance('p1'), instance('p2')],
            commonLabels: {},
          },
        ],
      ])
    );

    expect(loaded.flatRows.map((row) => (row.type === 'instance' ? row.instance.labels.pod : row.type))).toEqual([
      'group',
      'alertRule',
      'p1',
      'p2',
      'group',
    ]);
  });

  it("keeps an instance's row key when a refresh adds an instance before it", () => {
    const openRules = new Set(['group-team-a-alert-r1']);
    const keyOfP2 = (instances: Array<ReturnType<typeof instance>>) =>
      flattenWorkbenchRows(
        rows,
        expansion({ openRules }),
        new Map([['group-team-a-alert-r1', { instances, commonLabels: {} }]])
      ).flatRows.find((row) => row.type === 'instance' && row.instance.labels.pod === 'p2')?.key;

    expect(keyOfP2([instance('p1'), instance('p2')])).toBe(keyOfP2([instance('p0'), instance('p1'), instance('p2')]));
  });

  it('scopes an expanded rule to the labels of the groups above it, with "no value" as an empty string', () => {
    const nested = [group('team', EmptyLabelValue, [group('env', 'prod', [rule('r1')])])];
    const ruleKey = 'group-team-<no value>-group-env-prod-alert-r1';

    const { expandedRules } = flattenWorkbenchRows(
      nested,
      expansion({ groups: new Map([['group-team-<no value>', true]]), openRules: new Set([ruleKey]) }),
      new Map()
    );

    expect(expandedRules).toEqual([{ key: ruleKey, ruleUID: 'r1', groupLabels: { team: '', env: 'prod' } }]);
  });

  it('does not report rules hidden inside a collapsed group as expanded', () => {
    const { expandedRules } = flattenWorkbenchRows(
      rows,
      expansion({ groups: new Map([['group-team-a', false]]), openRules: new Set(['group-team-a-alert-r1']) }),
      new Map()
    );

    expect(expandedRules).toEqual([]);
  });
});
