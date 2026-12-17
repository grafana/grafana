import { type Control, Controller, type FieldValues, type Path } from 'react-hook-form';

import { t } from '@grafana/i18n';
import { Field, RadioButtonGroup } from '@grafana/ui';

import { type WorkflowOption } from '../types';

/**
 * Picks which of the two allowed workflows comes first in spec.workflows. The Save drawer starts on
 * the first one; the other stays selectable. Only meaningful when both workflows are enabled.
 */
export function DefaultWorkflowOption<T extends FieldValues>({
  control,
  name,
}: {
  control: Control<T>;
  name: Path<T>;
}) {
  const options: Array<{ label: string; value: WorkflowOption }> = [
    { label: t('provisioning.default-workflow.option-write', 'Synchronized branch'), value: 'write' },
    { label: t('provisioning.default-workflow.option-branch', 'New branch'), value: 'branch' },
  ];
  return (
    <Field
      noMargin
      label={t('provisioning.default-workflow.label', 'Default branch when saving')}
      description={t(
        'provisioning.default-workflow.description',
        'Which branch the save form starts on. The other one can still be selected when saving.'
      )}
    >
      <Controller
        name={name}
        control={control}
        render={({ field: { ref: _ref, ...field } }) => <RadioButtonGroup {...field} options={options} />}
      />
    </Field>
  );
}
