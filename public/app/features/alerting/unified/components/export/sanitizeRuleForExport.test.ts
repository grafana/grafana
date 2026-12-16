import { dump } from 'js-yaml';

import { type AlertRule, type RecordingRule } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';

import { sanitizeRuleForExport } from './sanitizeRuleForExport';

// Shape captured from a GET on /apis/rules.alerting.grafana.app/v0alpha1/namespaces/default/alertrules/<name>.
// Every server-populated field is present so the sanitizer has something to strip.
function fullAlertRule(overrides: Partial<AlertRule> = {}): AlertRule {
  return {
    apiVersion: 'rules.alerting.grafana.app/v0alpha1',
    kind: 'AlertRule',
    metadata: {
      name: 'rule-abc',
      namespace: 'default',
      uid: 'server-generated-uid',
      resourceVersion: '12345',
      generation: 3,
      creationTimestamp: '2026-01-01T00:00:00Z',
      managedFields: [{ manager: 'grafana', operation: 'Update' }],
      finalizers: ['some.finalizer/x'],
      labels: {
        'grafana.app/folder': 'folder-uid-1',
        'grafana.com/group': 'my-group',
        'grafana.com/group-index': '2',
        team: 'api',
      },
      annotations: {
        'grafana.app/folder': 'folder-uid-1',
        'grafana.app/provenance': 'file',
        'grafana.app/managedBy': 'grafana',
        'grafana.app/managerId': 'manager-123',
        'grafana.app/managerAllowsEdits': 'false',
        'grafana.app/managerSuspended': 'false',
        'grafana.app/sourceHash': 'abc123',
        'grafana.app/sourcePath': '/etc/grafana/rules.yaml',
        'grafana.app/updatedBy': 'alice',
        'grafana.app/updatedTimestamp': '2026-11-01T12:00:00Z',
        'alerting.grafana.app/prometheus-rule-definition': 'raw-prometheus-yaml',
        summary: 'CPU is high',
        description: 'The CPU usage went above the threshold',
      },
    },
    spec: {
      title: 'High CPU',
      paused: false,
      trigger: { interval: '1m' },
      expressions: {},
      execErrState: 'Error',
      noDataState: 'NoData',
    },
    status: { operatorStates: {} } as unknown as AlertRule['status'],
    ...overrides,
  };
}

function fullRecordingRule(): RecordingRule {
  const { status: _status, ...alert } = fullAlertRule();
  return {
    ...alert,
    kind: 'RecordingRule',
    spec: {
      title: 'Recorded metric',
      paused: false,
      metric: 'my_metric',
      trigger: { interval: '1m' },
      expressions: {},
      targetDatasourceUID: 'gdev-prometheus',
    },
  };
}

describe('sanitizeRuleForExport — top-level fields', () => {
  it('keeps apiVersion, kind and spec unchanged', () => {
    const rule = fullAlertRule();
    const out = sanitizeRuleForExport(rule);

    expect(out.apiVersion).toBe('rules.alerting.grafana.app/v0alpha1');
    expect(out.kind).toBe('AlertRule');
    expect(out.spec).toEqual(rule.spec);
  });

  it('drops the status field', () => {
    const out = sanitizeRuleForExport(fullAlertRule());
    expect(out).not.toHaveProperty('status');
  });
});

describe('sanitizeRuleForExport — metadata', () => {
  it('keeps metadata.name by default', () => {
    expect(sanitizeRuleForExport(fullAlertRule()).metadata.name).toBe('rule-abc');
  });

  it('strips server-populated metadata fields', () => {
    const { metadata } = sanitizeRuleForExport(fullAlertRule());
    expect(metadata).not.toHaveProperty('uid');
    expect(metadata).not.toHaveProperty('namespace');
    expect(metadata).not.toHaveProperty('resourceVersion');
    expect(metadata).not.toHaveProperty('generation');
    expect(metadata).not.toHaveProperty('creationTimestamp');
    expect(metadata).not.toHaveProperty('managedFields');
    expect(metadata).not.toHaveProperty('finalizers');
    expect(metadata).not.toHaveProperty('deletionTimestamp');
  });
});

describe('sanitizeRuleForExport — labels', () => {
  it('keeps the grafana.app/folder label', () => {
    const { metadata } = sanitizeRuleForExport(fullAlertRule());
    expect(metadata.labels?.['grafana.app/folder']).toBe('folder-uid-1');
  });

  // Kept so a PUT of the exported manifest keeps the rule in its group; a POST that renames the rule
  // is a copy flow and strips these itself.
  it('keeps grafana.com/group and grafana.com/group-index', () => {
    const { metadata } = sanitizeRuleForExport(fullAlertRule());
    expect(metadata.labels?.['grafana.com/group']).toBe('my-group');
    expect(metadata.labels?.['grafana.com/group-index']).toBe('2');
  });

  it('preserves user-defined labels', () => {
    const { metadata } = sanitizeRuleForExport(fullAlertRule());
    expect(metadata.labels?.team).toBe('api');
  });

  // The copy flow is expected to mutate the sanitized output to drop the group labels; that mutation
  // must not reach back into the source rule (which is often an RTK-cached object).
  it('returns a labels object that does not alias the source rule', () => {
    const rule = fullAlertRule();
    const { metadata } = sanitizeRuleForExport(rule);
    expect(metadata.labels).not.toBe(rule.metadata.labels);
    delete metadata.labels?.['grafana.com/group'];
    expect(rule.metadata.labels?.['grafana.com/group']).toBe('my-group');
  });
});

describe('sanitizeRuleForExport — annotations', () => {
  it('keeps the grafana.app/folder annotation', () => {
    const { metadata } = sanitizeRuleForExport(fullAlertRule());
    expect(metadata.annotations?.['grafana.app/folder']).toBe('folder-uid-1');
  });

  // Direct lookup via annotations[key] — `toHaveProperty` parses dots as nested paths, which would
  // silently pass for every key containing a dot (so grafana.app/foo looks like grafana → app/foo).
  it.each([
    'grafana.app/provenance',
    'grafana.app/managedBy',
    'grafana.app/managerId',
    'grafana.app/managerAllowsEdits',
    'grafana.app/managerSuspended',
    'grafana.app/sourceHash',
    'grafana.app/sourcePath',
    'grafana.app/createdBy',
    'grafana.app/updatedBy',
    'grafana.app/updatedTimestamp',
    'alerting.grafana.app/prometheus-rule-definition',
  ])('strips the %s annotation', (key) => {
    const rule = fullAlertRule();
    rule.metadata.annotations = { ...rule.metadata.annotations, [key]: 'stamped-by-server' };
    const { metadata } = sanitizeRuleForExport(rule);
    expect(metadata.annotations?.[key]).toBeUndefined();
  });

  it.each([
    'grafana.com/provenance',
    'grafana.com/managedBy',
    'grafana.com/managerId',
    'grafana.com/managerAllowsEdits',
    'grafana.com/managerSuspended',
    'grafana.com/sourceHash',
    'grafana.com/createdBy',
    'grafana.com/updatedBy',
    'grafana.com/updatedTimestamp',
    // Legacy-storage objects stamp the singular form (no 'd'); unified uses updatedTimestamp.
    'grafana.com/updateTimestamp',
  ])('strips the %s annotation (grafana.com/ form)', (key) => {
    const rule = fullAlertRule();
    rule.metadata.annotations = { ...rule.metadata.annotations, [key]: 'legacy-value' };
    const { metadata } = sanitizeRuleForExport(rule);
    expect(metadata.annotations?.[key]).toBeUndefined();
  });

  it('preserves user-defined annotations like summary and description', () => {
    const { metadata } = sanitizeRuleForExport(fullAlertRule());
    expect(metadata.annotations?.summary).toBe('CPU is high');
    expect(metadata.annotations?.description).toBe('The CPU usage went above the threshold');
  });
});

describe('sanitizeRuleForExport — recording rules', () => {
  it('sanitizes a RecordingRule the same way', () => {
    const out = sanitizeRuleForExport(fullRecordingRule());
    expect(out.kind).toBe('RecordingRule');
    expect(out.metadata).not.toHaveProperty('uid');
    expect(out.metadata).not.toHaveProperty('namespace');
    expect(out.metadata.annotations).not.toHaveProperty('grafana.app/provenance');
    expect(out.metadata.labels?.['grafana.com/group']).toBe('my-group');
  });
});

describe('sanitizeRuleForExport — missing optional pieces', () => {
  it('handles a rule with no annotations', () => {
    const rule = fullAlertRule();
    delete rule.metadata.annotations;
    const { metadata } = sanitizeRuleForExport(rule);
    // No crash; annotations field is absent or empty.
    expect(metadata.annotations ?? {}).toEqual({});
  });

  it('handles a rule with no labels', () => {
    const rule = fullAlertRule();
    delete rule.metadata.labels;
    const { metadata } = sanitizeRuleForExport(rule);
    expect(metadata.labels ?? {}).toEqual({});
  });

  it('omits metadata.name when the source has none, rather than keeping an undefined own property', () => {
    const rule = fullAlertRule();
    delete rule.metadata.name;
    const { metadata } = sanitizeRuleForExport(rule);
    // An own property name: undefined breaks js-yaml's dump; absence is the cross-cutting fix.
    expect(Object.prototype.hasOwnProperty.call(metadata, 'name')).toBe(false);
  });

  it('serializes to YAML via js-yaml dump without throwing when metadata.name is absent', () => {
    const rule = fullAlertRule();
    delete rule.metadata.name;
    const sanitized = sanitizeRuleForExport(rule);
    expect(() => dump(sanitized)).not.toThrow();
  });
});
