import { HttpResponse, http } from 'msw';
import { Route, Routes } from 'react-router-dom-v5-compat';
import { type Props as AutoSizerProps } from 'react-virtualized-auto-sizer';
import { render, screen } from 'test/test-utils';

import { getAPIBaseURL } from '@grafana/api-clients';
import { type RecordingRule } from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';
import { FlagKeys } from '@grafana/runtime/internal';
import { testWithFlags } from '@grafana/test-utils/unstable';
import { AccessControlAction } from 'app/types/accessControl';

import { setupMswServer } from '../../mockApi';
import { mockPreviewApiResponse } from '../../mocks/grafanaRulerApi';
import { grantPermissionsHelper } from '../../test/test-utils';
import { setupDataSources } from '../../testSetup/datasources';
import { mockDataSource } from '../../testSetup/mockDataSource';
import { recordingRuleFactory } from '../mocks/factories';
import { ruleUrl } from '../mocks/handlers';

import RecordingRuleModifyExportPage from './RecordingRuleModifyExportPage';

// Monaco is painful in jsdom; the export drawer uses AutoSizer which needs a measured container.
jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  CodeEditor: ({ value }: { value: string }) => <textarea data-testid="code-editor" value={value} readOnly />,
}));
jest.mock(
  'react-virtualized-auto-sizer',
  () =>
    ({ children }: AutoSizerProps) =>
      children({ height: 600, width: 800, scaledHeight: 600, scaledWidth: 800 })
);

const REPLACE_URL = `${getAPIBaseURL('rules.alerting.grafana.app', 'v1beta1')}/recordingrules/original-uid`;

const server = setupMswServer();

const rule = recordingRuleFactory.inFolder('folder-1').build({
  metadata: {
    name: 'original-uid',
    labels: { 'grafana.com/group': 'my-group', 'grafana.com/group-index': '2' },
    annotations: { 'grafana.app/managedBy': 'classic-api-provisioning' },
  },
  spec: {
    title: 'Original rule',
    expressions: {
      A: {
        datasourceUID: 'prom-uid',
        relativeTimeRange: { from: '600s', to: '0s' },
        model: { refId: 'A', expr: 'up' },
        source: true,
      },
    },
    metric: 'original_metric',
    targetDatasourceUID: 'prom-uid',
  },
});

function renderPage() {
  return render(
    <Routes>
      <Route path="/alerting/rules/recording/:uid/modify-export" element={<RecordingRuleModifyExportPage />} />
    </Routes>,
    { historyOptions: { initialEntries: ['/alerting/rules/recording/original-uid/modify-export'] } }
  );
}

describe('RecordingRuleModifyExportPage', () => {
  testWithFlags({ [FlagKeys.AlertingGmaOnlyListView]: true });

  beforeEach(() => {
    grantPermissionsHelper([AccessControlAction.AlertingRuleRead, AccessControlAction.AlertingRuleUpdate]);
    setupDataSources(
      mockDataSource({ name: 'Prometheus', uid: 'prom-uid', type: 'prometheus', isDefault: true }, { alerting: true })
    );
    mockPreviewApiResponse(server, []);
    server.use(http.get(ruleUrl('recording'), () => HttpResponse.json(rule)));
  });

  it('shows the edited rule as an update of the original', async () => {
    server.use(
      http.put<never, RecordingRule>(REPLACE_URL, async ({ request }) => {
        // Only a dry run may reach the API: anything else would save the rule.
        if (new URL(request.url).searchParams.get('dryRun') !== 'All') {
          return HttpResponse.json({ message: 'not a dry run' }, { status: 500 });
        }
        const body = await request.json();
        if (body.metadata.annotations?.['grafana.app/managedBy'] !== 'classic-api-provisioning') {
          return HttpResponse.json({ message: 'rule is managed by another provenance' }, { status: 409 });
        }
        return HttpResponse.json({ ...body, metadata: { ...body.metadata, resourceVersion: '2' } });
      })
    );
    const { user } = renderPage();

    const name = await screen.findByRole('textbox', { name: 'name' });
    expect(name).toHaveValue('Original rule');
    await user.clear(name);
    await user.type(name, 'Edited rule');
    await user.click(screen.getByRole('button', { name: 'Generate manifest' }));

    const manifest = (await screen.findByTestId<HTMLTextAreaElement>('code-editor')).value;
    expect(manifest).toContain('kind: RecordingRule');
    expect(manifest).toContain('name: original-uid');
    expect(manifest).toContain('title: Edited rule');
    expect(manifest).toContain('grafana.app/folder: folder-1');
    expect(manifest).toContain('grafana.com/group: my-group');
    expect(manifest).not.toContain('resourceVersion');
  });

  it('shows why the API rejected the rule instead of a manifest', async () => {
    server.use(
      http.put(REPLACE_URL, () =>
        HttpResponse.json(
          { kind: 'Status', status: 'Failure', message: 'folder does not exist', code: 403 },
          { status: 403 }
        )
      )
    );
    const { user } = renderPage();

    await user.click(await screen.findByRole('button', { name: 'Generate manifest' }));

    expect(await screen.findByText('folder does not exist')).toBeInTheDocument();
    expect(screen.queryByTestId('code-editor')).not.toBeInTheDocument();
  });
});
