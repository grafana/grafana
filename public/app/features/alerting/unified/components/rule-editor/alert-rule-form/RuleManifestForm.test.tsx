import { render, screen, waitFor } from 'test/test-utils';

import { ExpressionQueryType } from 'app/features/expressions/types';

import { setupMswServer } from '../../../mockApi';
import { getDefaultFormValues } from '../../../rule-editor/formDefaults';
import { setupDataSources } from '../../../testSetup/datasources';
import { mockDataSource } from '../../../testSetup/mockDataSource';
import { RuleFormType, type RuleFormValues } from '../../../types/rule-form';

import { RuleManifestForm } from './RuleManifestForm';

setupMswServer();

const ds = mockDataSource({ name: 'Prometheus', uid: 'prom-uid', type: 'prometheus', isDefault: true });

beforeEach(() => {
  setupDataSources(ds);
});

/** Pre-built form values so the default-queries path is skipped and the DAG doesn't throw. */
function alertRuleFormValues(overrides: Partial<RuleFormValues> = {}): RuleFormValues {
  return {
    ...getDefaultFormValues(),
    name: 'Test rule',
    type: RuleFormType.grafana,
    condition: 'B',
    queries: [
      {
        refId: 'A',
        datasourceUid: 'prom-uid',
        queryType: '',
        relativeTimeRange: { from: 900, to: 0 },
        model: { refId: 'A' },
      },
      {
        refId: 'B',
        datasourceUid: '__expr__',
        queryType: '',
        relativeTimeRange: { from: 900, to: 0 },
        model: { refId: 'B', type: ExpressionQueryType.threshold, conditions: [] },
      },
    ],
    ...overrides,
  };
}

describe('RuleManifestForm', () => {
  it('renders the Generate manifest and Cancel buttons', async () => {
    render(<RuleManifestForm kind="AlertRule" ruleForm={alertRuleFormValues()} />);
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /Generate manifest/i })).toBeInTheDocument();
    });
    expect(screen.getByRole('link', { name: /Cancel/i })).toBeInTheDocument();
  });

  it('starts recording rules with type=grafanaRecording so the form picker is correct', async () => {
    render(
      <RuleManifestForm kind="RecordingRule" ruleForm={alertRuleFormValues({ type: RuleFormType.grafanaRecording })} />
    );
    // The recording-rule step set omits the Annotations step (see GrafanaRuleFormSteps).
    await waitFor(() => {
      expect(screen.queryByRole('heading', { name: /Annotations/i })).not.toBeInTheDocument();
    });
  });
});
