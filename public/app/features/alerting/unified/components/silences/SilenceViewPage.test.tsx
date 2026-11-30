import { HttpResponse, delay } from 'msw';
import { Route, Routes, useLocation } from 'react-router-dom-v5-compat';
import { clickSelectOption } from 'test/helpers/selectOptionInTest';
import { render, screen, waitFor } from 'test/test-utils';

import { AlertState, SilenceState } from 'app/plugins/datasource/alertmanager/types';
import { AccessControlAction } from 'app/types/accessControl';

import { setupMswServer } from '../../mockApi';
import {
  MOCK_SILENCE_ID_EXISTING,
  grantUserPermissions,
  mockAlertmanagerAlert,
  mockDataSource,
  mockSilence,
} from '../../mocks';
import {
  setAlertmanagerAlertsHandler,
  setSilenceDeleteResolver,
  setSilenceGetResolver,
} from '../../mocks/server/configure';
import { MOCK_GRAFANA_ALERT_RULE_TITLE } from '../../mocks/server/constants';
import { setupDataSources } from '../../testSetup/datasources';
import { DataSourceType } from '../../utils/datasource';

import SilenceViewPage from './SilenceViewPage';

const MOCK_RULE_UID = 'abc-rule-uid-123';
const externalAlertmanager = mockDataSource({
  name: 'external-alertmanager',
  uid: 'external-alertmanager-uid',
  type: DataSourceType.Alertmanager,
});

setupMswServer();

function RoutedSilenceViewPage() {
  // GrafanaRouteWrapper re-renders the page when the Alertmanager query parameter changes.
  useLocation();
  return <SilenceViewPage />;
}

function renderSilenceViewPage(silenceId: string, alertmanagerName?: string) {
  const search = alertmanagerName ? `?alertmanager=${encodeURIComponent(alertmanagerName)}` : '';

  return render(
    <Routes>
      <Route path="/alerting/silence/:id/view" element={<RoutedSilenceViewPage />} />
    </Routes>,
    {
      historyOptions: {
        initialEntries: [`/alerting/silence/${silenceId}/view${search}`],
      },
    }
  );
}

describe('SilenceViewPage', () => {
  beforeEach(() => {
    grantUserPermissions([AccessControlAction.AlertingInstanceRead, AccessControlAction.AlertingSilenceRead]);

    // Return no alerts by default to avoid duplicate key warnings from mock data
    setAlertmanagerAlertsHandler([]);
  });

  it('should show loading state initially', () => {
    renderSilenceViewPage(MOCK_SILENCE_ID_EXISTING);
    expect(screen.getByText(/Loading silence/)).toBeInTheDocument();
  });

  it('should render silence details for an existing silence', async () => {
    renderSilenceViewPage(MOCK_SILENCE_ID_EXISTING);

    expect(await screen.findByText('Happy path silence')).toBeInTheDocument();
    expect(screen.getByText('active')).toBeInTheDocument();
  });

  it('should render matchers for an existing silence', async () => {
    renderSilenceViewPage(MOCK_SILENCE_ID_EXISTING);

    expect(await screen.findByText('Happy path silence')).toBeInTheDocument();
    expect(screen.getByText(/foo=bar/)).toBeInTheDocument();
  });

  it('should show not found for non-existent silence', async () => {
    renderSilenceViewPage('non-existent-id');

    expect(await screen.findByText(/not found/i)).toBeInTheDocument();
  });

  it('should show error state on API failure', async () => {
    setSilenceGetResolver(() => {
      return HttpResponse.json({ message: 'Internal server error' }, { status: 500 });
    });

    renderSilenceViewPage(MOCK_SILENCE_ID_EXISTING);

    expect(await screen.findByText(/Error loading silence/)).toBeInTheDocument();
  });

  it('should display affected alerts when present', async () => {
    const silenceId = MOCK_SILENCE_ID_EXISTING;
    setAlertmanagerAlertsHandler([
      mockAlertmanagerAlert({
        fingerprint: 'unique-fingerprint-1',
        status: { state: AlertState.Suppressed, silencedBy: [silenceId], inhibitedBy: [] },
        labels: { alertname: 'TestAlert', severity: 'warning' },
      }),
    ]);

    renderSilenceViewPage(silenceId);

    expect(await screen.findByText('Happy path silence')).toBeInTheDocument();
    expect(await screen.findByText('TestAlert')).toBeInTheDocument();
  });

  it('should show alert rule link when metadata is present', async () => {
    const silenceId = 'silence-with-rule-metadata';
    const silenceWithRule = mockSilence({
      id: silenceId,
      comment: 'Silence targeting a specific rule',
      metadata: {
        rule_title: MOCK_GRAFANA_ALERT_RULE_TITLE,
        rule_uid: MOCK_RULE_UID,
      },
    });

    setSilenceGetResolver(({ request }) => {
      const ruleMetadataQueryParam = new URL(request.url).searchParams.get('ruleMetadata');
      const { metadata, ...silence } = silenceWithRule;
      return HttpResponse.json({
        ...silence,
        ...(ruleMetadataQueryParam && { metadata }),
      });
    });

    renderSilenceViewPage(silenceId);

    const ruleLink = await screen.findByRole('link', { name: MOCK_GRAFANA_ALERT_RULE_TITLE });
    expect(ruleLink).toBeInTheDocument();
    const parsedRuleLink = new URL(ruleLink.getAttribute('href') ?? '', 'http://localhost');
    expect(parsedRuleLink.pathname).toBe(`/alerting/grafana/${encodeURIComponent(MOCK_RULE_UID)}/view`);
    expect(parsedRuleLink.searchParams.get('returnTo')).toBe(`/alerting/silence/${silenceId}/view`);
  });

  it('should show a warning when the targeted alert rule is unavailable', async () => {
    const silenceId = 'silence-with-dangling-rule';
    const silenceWithDanglingRule = mockSilence({
      id: silenceId,
      comment: 'Silence targeting a deleted rule',
      metadata: {
        rule_uid: MOCK_RULE_UID,
      },
    });

    setSilenceGetResolver(({ request }) => {
      const ruleMetadataQueryParam = new URL(request.url).searchParams.get('ruleMetadata');
      const { metadata, ...silence } = silenceWithDanglingRule;
      return HttpResponse.json({
        ...silence,
        ...(ruleMetadataQueryParam && { metadata }),
      });
    });

    renderSilenceViewPage(silenceId);

    expect(await screen.findByText(/alert rule unavailable/i)).toBeInTheDocument();
    expect(screen.getByLabelText('Alert rule unavailable')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: MOCK_GRAFANA_ALERT_RULE_TITLE })).not.toBeInTheDocument();
  });

  describe('unsilence', () => {
    it.each(['Grafana', 'external'] as const)('expires a silence on the %s Alertmanager', async (manager) => {
      const isExternal = manager === 'external';
      if (isExternal) {
        setupDataSources(externalAlertmanager);
        grantUserPermissions([
          AccessControlAction.AlertingInstancesExternalRead,
          AccessControlAction.AlertingInstancesExternalWrite,
        ]);
      } else {
        grantUserPermissions([
          AccessControlAction.AlertingInstanceRead,
          AccessControlAction.AlertingSilenceRead,
          AccessControlAction.AlertingSilenceUpdate,
        ]);
      }

      const datasourceUid = isExternal ? externalAlertmanager.uid : 'grafana';
      const silence = mockSilence({ id: MOCK_SILENCE_ID_EXISTING });
      if (isExternal) {
        delete silence.accessControl;
      }
      setSilenceGetResolver(() => HttpResponse.json(silence));
      setSilenceDeleteResolver(({ params }) => {
        if (params.datasourceUid !== datasourceUid || params.uuid !== silence.id) {
          return HttpResponse.json({ message: 'silence not found' }, { status: 404 });
        }
        silence.status.state = SilenceState.Expired;
        return HttpResponse.json({ message: 'silence deleted' });
      });

      const { user } = renderSilenceViewPage(silence.id, isExternal ? externalAlertmanager.name : undefined);

      await user.click(await screen.findByRole('button', { name: 'Unsilence' }));

      expect(await screen.findByText('expired')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Unsilence' })).not.toBeInTheDocument();
    });

    it('should refresh the affected alerts after expiring the silence', async () => {
      grantUserPermissions([
        AccessControlAction.AlertingInstanceRead,
        AccessControlAction.AlertingSilenceRead,
        AccessControlAction.AlertingSilenceUpdate,
      ]);
      setAlertmanagerAlertsHandler([
        mockAlertmanagerAlert({
          fingerprint: 'unique-fingerprint-1',
          status: { state: AlertState.Suppressed, silencedBy: [MOCK_SILENCE_ID_EXISTING], inhibitedBy: [] },
          labels: { alertname: 'TestAlert', severity: 'warning' },
        }),
      ]);
      setSilenceDeleteResolver(() => {
        setAlertmanagerAlertsHandler([]);
        return HttpResponse.json({ message: 'silence deleted' });
      });

      const { user } = renderSilenceViewPage(MOCK_SILENCE_ID_EXISTING);

      expect(await screen.findByText('TestAlert')).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: 'Unsilence' }));

      await waitFor(() => expect(screen.queryByText('TestAlert')).not.toBeInTheDocument());
    });

    it('should not show Unsilence when the silence is not writable', async () => {
      const silenceId = 'read-only-silence';
      const readOnlySilence = mockSilence({
        id: silenceId,
        accessControl: { create: true, read: true, write: false },
      });
      setSilenceGetResolver(() => HttpResponse.json(readOnlySilence));

      renderSilenceViewPage(silenceId);

      expect(await screen.findByText(readOnlySilence.comment)).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Unsilence' })).not.toBeInTheDocument();
    });

    it('should not show Unsilence for an expired silence', async () => {
      grantUserPermissions([
        AccessControlAction.AlertingInstanceRead,
        AccessControlAction.AlertingSilenceRead,
        AccessControlAction.AlertingSilenceUpdate,
      ]);
      const silenceId = 'expired-silence';
      const expiredSilence = mockSilence({ id: silenceId, status: { state: SilenceState.Expired } });
      setSilenceGetResolver(() => HttpResponse.json(expiredSilence));

      renderSilenceViewPage(silenceId);

      expect(await screen.findByText(expiredSilence.comment)).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Unsilence' })).not.toBeInTheDocument();
    });

    it('hides Unsilence while loading the silence from another Alertmanager', async () => {
      setupDataSources(externalAlertmanager);
      grantUserPermissions([
        AccessControlAction.AlertingInstanceRead,
        AccessControlAction.AlertingSilenceRead,
        AccessControlAction.AlertingSilenceUpdate,
        AccessControlAction.AlertingInstancesExternalRead,
        AccessControlAction.AlertingInstancesExternalWrite,
      ]);
      setSilenceGetResolver(async ({ params }) => {
        if (params.datasourceUid === externalAlertmanager.uid) {
          await delay('infinite');
        }
        return HttpResponse.json(mockSilence({ id: MOCK_SILENCE_ID_EXISTING }));
      });

      renderSilenceViewPage(MOCK_SILENCE_ID_EXISTING);

      expect(await screen.findByRole('button', { name: 'Unsilence' })).toBeEnabled();
      await clickSelectOption(screen.getByTestId('alertmanager-picker'), externalAlertmanager.name);

      expect(await screen.findByText(externalAlertmanager.name)).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Unsilence' })).not.toBeInTheDocument();
      expect(screen.getByText(/Loading silence/)).toBeInTheDocument();
    });
  });
});
