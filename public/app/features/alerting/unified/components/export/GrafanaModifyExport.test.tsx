import * as React from 'react';
import { Route, Routes } from 'react-router-dom-v5-compat';
import { type Props } from 'react-virtualized-auto-sizer';
import { render, screen } from 'test/test-utils';

import { setupMswServer } from '../../mockApi';
import { grafanaRulerRule } from '../../mocks/grafanaRulerApi';
import { getAlertRuleHandlerV1Beta1, mockK8sAlertRule } from '../../mocks/server/handlers/k8s/alertRules.k8s';
import {
  getRecordingRuleHandlerV1Beta1,
  mockK8sRecordingRule,
} from '../../mocks/server/handlers/k8s/recordingrules.k8s';
import { setupDataSources } from '../../testSetup/datasources';
import { mockDataSource } from '../../testSetup/mockDataSource';

import GrafanaModifyExport from './GrafanaModifyExport';

jest.mock('app/core/components/AppChrome/AppChromeUpdate', () => ({
  AppChromeUpdate: ({ actions }: { actions: React.ReactNode }) => <div>{actions}</div>,
}));

jest.mock('react-virtualized-auto-sizer', () => {
  return ({ children }: Props) =>
    children({
      height: 600,
      scaledHeight: 600,
      scaledWidth: 1,
      width: 1,
    });
});
jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  CodeEditor: ({ value }: { value: string }) => <textarea data-testid="code-editor" value={value} readOnly />,
}));

const dataSources = {
  default: mockDataSource({ type: 'prometheus', name: 'Prom', isDefault: true }, { alerting: true }),
};

function renderModifyExport(ruleId: string) {
  render(
    <Routes>
      <Route path="/alerting/:id/modify-export" element={<GrafanaModifyExport />} />
    </Routes>,
    {
      historyOptions: { initialEntries: [`/alerting/${ruleId}/modify-export`] },
    }
  );
}

const server = setupMswServer();

describe('GrafanaModifyExport', () => {
  setupDataSources(dataSources.default);

  it('renders the RuleManifestForm seeded from the fetched alert rule', async () => {
    const rule = mockK8sAlertRule({
      uid: grafanaRulerRule.grafana_alert.uid,
      title: grafanaRulerRule.grafana_alert.title,
    });
    server.use(getAlertRuleHandlerV1Beta1([rule]));

    renderModifyExport(grafanaRulerRule.grafana_alert.uid);

    // Form name input reflects the fetched rule's title.
    expect(await screen.findByRole('textbox', { name: 'name' })).toHaveValue('Grafana-rule');
    // Alert rules show the notifications section (via NotificationsStep).
    expect(screen.getByText('Configure notifications')).toBeInTheDocument();
  });

  it('renders the RuleManifestForm seeded from the fetched recording rule', async () => {
    const rule = mockK8sRecordingRule({ uid: 'rec-1', title: 'cpu:usage:rate5m' });
    server.use(getRecordingRuleHandlerV1Beta1([rule]));

    renderModifyExport('rec-1');

    // Form name input reflects the fetched rule's title.
    expect(await screen.findByRole('textbox', { name: 'name' })).toHaveValue('cpu:usage:rate5m');
    // Recording rules show "Add labels" rather than "Configure notifications".
    expect(screen.queryByText('Configure notifications')).not.toBeInTheDocument();
  });
});
