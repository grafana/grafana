import { mockGrafanaRulerRule, mockRulerAlertingRule } from '../../mocks';

import { filterRulerRulesConfig } from './rulesFilter';

describe('filterRulerRulesConfig', () => {
  it('skips Grafana-managed rules, since the convert API only imports data source rules', () => {
    const dataSourceRule = mockRulerAlertingRule({ alert: 'HighCPU' });

    const result = filterRulerRulesConfig({ ns: [{ name: 'group', rules: [dataSourceRule, mockGrafanaRulerRule()] }] });

    expect(result).toEqual({
      filteredConfig: { ns: [{ name: 'group', rules: [dataSourceRule] }] },
      someRulesAreSkipped: true,
    });
  });

  it('only exempts alerting rules in the actual legacy Synthetics group', () => {
    const synthetics = mockRulerAlertingRule({ alert: 'Renamed', labels: { namespace: 'synthetic_monitoring' } });
    const hasOrigin = mockRulerAlertingRule({ alert: 'Edited', labels: { __grafana_origin: 'plugin/other' } });
    const hasIntegrationLabel = mockRulerAlertingRule({
      alert: 'Edited integration label',
      labels: { namespace: 'integrations-edit' },
    });
    const recording = { record: 'instance_job_severity:probe_success:mean5m', expr: 'avg(probe_success)' };
    const excludedRecording = { ...recording, labels: { namespace: 'synthetic_monitoring' } };

    const result = filterRulerRulesConfig({
      synthetic_monitoring: [
        {
          name: 'default',
          rules: [synthetics, hasOrigin, hasIntegrationLabel, recording, excludedRecording, mockGrafanaRulerRule()],
        },
        { name: 'other', rules: [synthetics, hasOrigin, hasIntegrationLabel] },
      ],
      other: [{ name: 'default', rules: [synthetics, hasOrigin, hasIntegrationLabel] }],
    });

    expect(result).toEqual({
      filteredConfig: {
        synthetic_monitoring: [{ name: 'default', rules: [synthetics, hasOrigin, hasIntegrationLabel, recording] }],
      },
      someRulesAreSkipped: true,
    });
  });
});
