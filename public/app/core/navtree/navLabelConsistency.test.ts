import { APP_SETTINGS_LABEL, applyNavLabelConsistency } from './navLabelConsistency';

describe('applyNavLabelConsistency', () => {
  const tree = [
    {
      id: 'observability',
      text: 'Observability',
      children: [
        {
          id: 'plugin-page-grafana-k8s-app',
          text: 'Kubernetes',
          url: '/a/grafana-k8s-app/home',
          children: [
            { id: 'k8s-config', text: 'Configuration', url: '/a/grafana-k8s-app/configuration' },
            { id: 'k8s-clusters', text: 'Clusters', url: '/a/grafana-k8s-app/clusters' },
          ],
        },
        { id: 'sm-config', text: 'Config', url: '/grafana/a/grafana-synthetic-monitoring-app/config' },
      ],
    },
    { id: 'core-config', text: 'Configuration', url: '/connections' },
  ];

  it('gives every app settings page one name and keeps other entries', () => {
    const [observability, core] = applyNavLabelConsistency(tree);
    const [k8s, synthetics] = observability.children!;

    expect(k8s.children!.map((c) => c.text)).toEqual([APP_SETTINGS_LABEL, 'Clusters']);
    // Under a sub-path too
    expect(synthetics.text).toBe(APP_SETTINGS_LABEL);
    // Only apps' entries are renamed
    expect(core.text).toBe('Configuration');
  });

  it('puts Title Case labels in sentence case and ignores labels an app has already changed', () => {
    const changes = [{ app: 'grafana-cmab-app', from: 'Usage Alerts', to: 'Usage alerts' }];
    const [alerts, other] = applyNavLabelConsistency(
      [
        { id: 'a', text: 'Usage Alerts', url: '/a/grafana-cmab-app/usage-alerts' },
        { id: 'b', text: 'Usage alerts now', url: '/a/grafana-cmab-app/other' },
      ],
      changes
    );

    expect(alerts.text).toBe('Usage alerts');
    expect(other.text).toBe('Usage alerts now');
  });
});
