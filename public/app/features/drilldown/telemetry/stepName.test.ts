import { stepName } from './stepName';

const filter = (key: string) => ({ key, value: 'v', operator: '=' as const, kind: 'label' as const });

describe('stepName', () => {
  it('names the full label set', () => {
    expect(stepName({ kind: 'full', dropped: [] })).toBe('Full label set');
  });

  it('names a swap by the field and the label', () => {
    expect(stepName({ kind: 'rename', role: 'cluster', field: 'k8s_cluster_name', dropped: [] })).toBe(
      'Use k8s_cluster_name for cluster'
    );
  });

  it('names a left-out step by the filters it leaves out', () => {
    expect(stepName({ kind: 'drop', dropped: [filter('namespace')] })).toBe('Without namespace');
    expect(stepName({ kind: 'drop', dropped: [filter('a'), filter('b')] })).toBe('Without a, b');
  });

  it('names the service identity and workload steps', () => {
    expect(stepName({ kind: 'identity', dropped: [] })).toBe('Service identity');
    expect(stepName({ kind: 'workload', dropped: [] })).toBe('Workload log stream');
  });
});
