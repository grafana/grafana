import { render, screen } from 'test/test-utils';

import { setupMockServer } from '@grafana/test-utils/server';

import { setupBackendSrv } from '../../mockApi';
import { mockCombinedRule, mockDataSource } from '../../mocks';
import { alertingFactory } from '../../mocks/server/db';
import { setupDataSources } from '../../testSetup/datasources';

import { RECEIVER_NAME, listContactPointsScenario } from './ContactPointLink.scenario';
import { Details } from './Details';

const server = setupMockServer();

const TARGET_DS = mockDataSource({ uid: 'target-ds-uid', name: 'Target data source' });
const OTHER_TARGET_DS = mockDataSource({ uid: 'other-target-ds-uid', name: 'Other target' });

function recordingRuleWithTarget(targetDatasourceUid: string) {
  return mockCombinedRule({
    rulerRule: alertingFactory.ruler.grafana.recordingRule.build({
      grafana_alert: {
        record: { from: 'A', metric: 'my_metric', target_datasource_uid: targetDatasourceUid },
      },
    }),
  });
}

beforeAll(() => {
  setupBackendSrv();
  setupDataSources(TARGET_DS, OTHER_TARGET_DS);
});

describe('Details', () => {
  beforeEach(() => {
    // we'll re-use the scenario from the contact point link component
    server.use(...listContactPointsScenario);
  });

  it('should show paused rule', async () => {
    const rule = mockCombinedRule({
      rulerRule: alertingFactory.ruler.grafana.recordingRule.build({
        grafana_alert: {
          is_paused: true,
        },
      }),
    });

    render(<Details rule={rule} />);
    expect(await screen.findByText(/Alert evaluation currently paused/i)).toBeInTheDocument();
  });

  it('should link to the target data source of a recording rule', async () => {
    render(<Details rule={recordingRuleWithTarget(TARGET_DS.uid)} />);

    const link = await screen.findByRole('link', { name: /Target data source/ });
    expect(link).toHaveAttribute('href', `/connections/datasources/edit/${TARGET_DS.uid}`);
  });

  it('should show the uid without a link when the target data source does not exist', async () => {
    render(<Details rule={recordingRuleWithTarget('missing-ds-uid')} />);

    expect(await screen.findByText('missing-ds-uid')).toBeInTheDocument();
    expect(screen.queryByAltText('datasource logo')).not.toBeInTheDocument();
  });

  it('should link to the new target data source when the target changes', async () => {
    const { rerender } = render(<Details rule={recordingRuleWithTarget(TARGET_DS.uid)} />);
    expect(await screen.findByRole('link', { name: /Target data source/ })).toBeInTheDocument();

    rerender(<Details rule={recordingRuleWithTarget(OTHER_TARGET_DS.uid)} />);

    expect(screen.queryByRole('link', { name: /Target data source/ })).not.toBeInTheDocument();
    const link = await screen.findByRole('link', { name: /Other target/ });
    expect(link).toHaveAttribute('href', `/connections/datasources/edit/${OTHER_TARGET_DS.uid}`);
  });

  it('should render simplified routing information', async () => {
    const rule = mockCombinedRule({
      rulerRule: alertingFactory.ruler.grafana.alertingRule.build({
        grafana_alert: {
          notification_settings: {
            receiver: RECEIVER_NAME,
            active_time_intervals: ['ati1', 'ati2'],
            group_by: ['g1', 'g2'],
            group_interval: '6m',
            group_wait: '15m',
            repeat_interval: '6h',
            mute_time_intervals: ['mti1', 'mti2'],
          },
        },
      }),
    });

    render(<Details rule={rule} />);

    // wait for the reciever link to be loaded
    expect(await screen.findByRole('link', { name: RECEIVER_NAME })).toBeInTheDocument();

    expect(screen.getByRole('link', { name: 'ati1' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'ati2' })).toBeInTheDocument();

    expect(screen.getByText(/g1, g2/i)).toBeInTheDocument();

    expect(screen.getByRole('link', { name: 'mti1' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'mti2' })).toBeInTheDocument();

    expect(screen.getByText(/6m/i)).toBeInTheDocument();
    expect(screen.getByText(/15m/i)).toBeInTheDocument();
    expect(screen.getByText(/6h/i)).toBeInTheDocument();
  });

  describe('notification policy routing display', () => {
    it('should display notification policy name as a link to the policy tree when notification_settings.policy is set', async () => {
      const POLICY_NAME = 'TestPolicy';
      const rule = mockCombinedRule({
        rulerRule: alertingFactory.ruler.grafana.alertingRule.build({
          grafana_alert: {
            notification_settings: {
              policy: POLICY_NAME,
            },
          },
        }),
      });

      render(<Details rule={rule} />);

      expect(await screen.findByText('Notification policy')).toBeInTheDocument();
      const policyLink = screen.getByRole('link', { name: POLICY_NAME });
      expect(policyLink).toBeInTheDocument();
      expect(policyLink).toHaveAttribute('href', expect.stringContaining(`includeTree=${POLICY_NAME}`));
      expect(policyLink).toHaveAttribute('href', expect.stringContaining('alertmanager=grafana'));
      expect(screen.queryByText('Contact point')).not.toBeInTheDocument();
    });

    it('should display legacy __grafana_managed_route__ label value as a link to the policy tree', async () => {
      const POLICY_NAME = 'LegacyPolicy';
      const rule = mockCombinedRule({
        rulerRule: alertingFactory.ruler.grafana.alertingRule.build({
          grafana_alert: {
            notification_settings: undefined,
          },
          labels: { __grafana_managed_route__: POLICY_NAME },
        }),
      });

      render(<Details rule={rule} />);

      expect(await screen.findByText('Notification policy')).toBeInTheDocument();
      const policyLink = screen.getByRole('link', { name: POLICY_NAME });
      expect(policyLink).toBeInTheDocument();
      expect(policyLink).toHaveAttribute('href', expect.stringContaining(`includeTree=${POLICY_NAME}`));
      expect(policyLink).toHaveAttribute('href', expect.stringContaining('alertmanager=grafana'));
      expect(screen.queryByText('Default policy')).not.toBeInTheDocument();
    });

    it('should not show the Notification configuration section for a rule with no custom routing at all', async () => {
      const rule = mockCombinedRule({
        rulerRule: alertingFactory.ruler.grafana.alertingRule.build({
          grafana_alert: {
            notification_settings: undefined,
          },
        }),
      });

      render(<Details rule={rule} />);

      expect(await screen.findByText('Rule type')).toBeInTheDocument();
      expect(screen.queryByText('Notification configuration')).not.toBeInTheDocument();
    });
  });
});
