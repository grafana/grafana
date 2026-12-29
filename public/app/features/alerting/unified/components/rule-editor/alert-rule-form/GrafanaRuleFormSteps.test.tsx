import { FormProvider, useForm } from 'react-hook-form';
import { render, screen, waitFor } from 'test/test-utils';

import { getDefaultFormValues } from '../../../rule-editor/formDefaults';
import { RuleFormType, type RuleFormValues } from '../../../types/rule-form';

import { GrafanaRuleFormSteps } from './GrafanaRuleFormSteps';

function Harness({ type }: { type: RuleFormType }) {
  const form = useForm<RuleFormValues>({ defaultValues: { ...getDefaultFormValues(type), type } });
  return (
    <FormProvider {...form}>
      <GrafanaRuleFormSteps type={type} />
    </FormProvider>
  );
}

describe('GrafanaRuleFormSteps', () => {
  it('renders the annotations step for Grafana-managed alert rules', async () => {
    render(<Harness type={RuleFormType.grafana} />);
    // AnnotationsStep renders as a fieldset (group) with label "Configure notification message"
    await waitFor(() => {
      expect(screen.getByRole('group', { name: /Configure notification message/i })).toBeInTheDocument();
    });
  });

  it('omits the annotations step for Grafana-managed recording rules', async () => {
    render(<Harness type={RuleFormType.grafanaRecording} />);
    await waitFor(() => {
      expect(screen.queryByRole('group', { name: /Configure notification message/i })).not.toBeInTheDocument();
    });
  });
});
