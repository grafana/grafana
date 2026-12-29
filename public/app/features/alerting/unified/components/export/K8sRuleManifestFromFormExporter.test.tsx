import { type Props as AutoSizerProps } from 'react-virtualized-auto-sizer';
import { render, screen, userEvent } from 'test/test-utils';

import { AccessControlAction } from 'app/types/accessControl';

import { setupMswServer } from '../../mockApi';
import { createAlertRuleHandlerV1Beta1 } from '../../mocks/server/handlers/k8s/alertRules.k8s';
import { getDefaultFormValues } from '../../rule-editor/formDefaults';
import { grantPermissionsHelper } from '../../test/test-utils';
import { setupDataSources } from '../../testSetup/datasources';
import { RuleFormType, type RuleFormValues } from '../../types/rule-form';
import { getDefaultQueries } from '../../utils/rule-form';

import { K8sRuleManifestFromFormExporter } from './K8sRuleManifestFromFormExporter';

jest.mock('react-virtualized-auto-sizer', () => {
  return ({ children }: AutoSizerProps) =>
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

const server = setupMswServer();

function formValues(overrides: Partial<RuleFormValues> = {}): RuleFormValues {
  return {
    ...getDefaultFormValues(),
    name: 'CPU high',
    type: RuleFormType.grafana,
    condition: 'C',
    queries: getDefaultQueries(false),
    folder: { uid: 'folder-uid-1', title: 'Team A' },
    labels: [{ key: 'team', value: 'a' }],
    annotations: [{ key: 'summary', value: 'CPU is high' }],
    evaluateEvery: '1m',
    ...overrides,
  };
}

function renderExporter(values: RuleFormValues, kind: 'AlertRule' | 'RecordingRule' = 'AlertRule') {
  return render(<K8sRuleManifestFromFormExporter values={values} kind={kind} onClose={jest.fn()} />);
}

beforeEach(() => {
  setupDataSources();
  grantPermissionsHelper([AccessControlAction.AlertingRuleCreate]);
});

describe('K8sRuleManifestFromFormExporter', () => {
  it('renders the sanitized AlertRule manifest built from form values', async () => {
    renderExporter(formValues());

    const editor = (await screen.findByTestId('code-editor')) as HTMLTextAreaElement;
    expect(editor.value).toContain('apiVersion: rules.alerting.grafana.app/v1beta1');
    expect(editor.value).toContain('kind: AlertRule');
    expect(editor.value).toContain('title: CPU high');
    expect(editor.value).toContain('grafana.app/folder: folder-uid-1');
    // Copy semantics: no metadata.name
    expect(editor.value).not.toContain('name:');
    // Nothing server-populated leaked in
    expect(editor.value).not.toContain('resourceVersion');
    expect(editor.value).not.toContain('managedFields');
  });

  it('renders a RecordingRule manifest when kind is RecordingRule', async () => {
    renderExporter(
      formValues({ type: RuleFormType.grafanaRecording, metric: 'my_metric', targetDatasourceUid: 'ds' }),
      'RecordingRule'
    );

    const editor = (await screen.findByTestId('code-editor')) as HTMLTextAreaElement;
    expect(editor.value).toContain('kind: RecordingRule');
    expect(editor.value).toContain('metric: my_metric');
  });

  it('shows the success alert on a 201 Validate response', async () => {
    server.use(createAlertRuleHandlerV1Beta1(() => ({ status: 201, body: { ok: true } })));
    renderExporter(formValues());

    await userEvent.click(await screen.findByRole('button', { name: /Validate/i }));
    expect(await screen.findByRole('status', { name: /validated/i })).toBeInTheDocument();
  });

  it('shows an error alert with the server message on 400', async () => {
    server.use(createAlertRuleHandlerV1Beta1(() => ({ status: 400, body: { message: 'spec.title is required' } })));
    renderExporter(formValues());

    await userEvent.click(await screen.findByRole('button', { name: /Validate/i }));
    expect(await screen.findByText(/spec\.title is required/i)).toBeInTheDocument();
  });

  it('shows the 409-specific title on a name clash', async () => {
    server.use(
      createAlertRuleHandlerV1Beta1(() => ({ status: 409, body: { message: 'a rule with this UID already exists' } }))
    );
    renderExporter(formValues());

    await userEvent.click(await screen.findByRole('button', { name: /Validate/i }));
    // Both title and server message contain "already exists"; assert against the specific 409 title.
    expect(await screen.findByText(/A rule with this name already exists in the folder/i)).toBeInTheDocument();
  });

  it('hides the Validate button when the user lacks AlertingRuleCreate', async () => {
    grantPermissionsHelper([]);
    renderExporter(formValues());

    expect(screen.queryByRole('button', { name: /Validate/i })).not.toBeInTheDocument();
    // Copy and Download stay enabled though
    expect(screen.getByRole('button', { name: /Copy code/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Download/i })).toBeInTheDocument();
  });
});
