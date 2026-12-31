import { findLast, findLastIndex } from 'lodash';
import { useFormContext, useWatch } from 'react-hook-form';

import { selectors } from '@grafana/e2e-selectors';
import { Trans, t } from '@grafana/i18n';
import { Button, Field, Input, Stack, Text } from '@grafana/ui';

import { type RuleFormValues } from '../../../types/rule-form';
import { DOCS_URL_ANNOTATION_LABEL } from '../../../utils/docs';
import { isRecordingRuleByType } from '../../../utils/rules';
import { NeedHelpInfo } from '../NeedHelpInfo';

import { LabelsInRule } from './LabelsField';

interface LabelsFieldInFormProps {
  onEditClick: () => void;
  qualityErrors?: ReadonlyMap<string, string>;
}
export function LabelsFieldInForm({ onEditClick, qualityErrors }: LabelsFieldInFormProps) {
  const { control, getValues, setValue } = useFormContext<RuleFormValues>();

  const [labels, type] = useWatch({ control, name: ['labels', 'type'] });

  const isRecordingRule = type ? isRecordingRuleByType(type) : false;

  const text = isRecordingRule
    ? t('alerting.alertform.labels.recording', 'Add labels to your rule.')
    : t(
        'alerting.alertform.labels.alerting',
        'Add labels to your rule for searching, silencing, or routing to a notification policy.'
      );

  const hasLabels = Object.keys(labels).length > 0 && labels.some((label) => label.key || label.value);

  function setLabelValue(key: string, value: string) {
    const nextLabels = [...getValues('labels')];
    const index = findLastIndex(nextLabels, (label) => label.key.trim() === key);
    if (index < 0) {
      nextLabels.push({ key, value });
    } else {
      nextLabels[index] = { key, value };
    }
    setValue('labels', nextLabels, { shouldDirty: true });
  }

  return (
    <Stack direction="column" gap={2}>
      <Stack direction="column" gap={1}>
        <Text element="h5">
          <Trans i18nKey="alerting.labels-field-in-form.labels">Labels</Trans>
        </Text>
        <Stack direction={'column'} gap={1}>
          <Stack direction={'row'} gap={1}>
            <Text variant="bodySmall" color="secondary">
              {text}
            </Text>
            <NeedHelpInfo
              externalLink={DOCS_URL_ANNOTATION_LABEL}
              linkText={`Read about labels`}
              contentText="The dropdown only displays labels that you have previously used for alerts.
              Select a label from the options below or type in a new one."
              title={t('alerting.labels-field-in-form.title-labels', 'Labels')}
            />
          </Stack>
        </Stack>
      </Stack>
      <Stack direction="row" gap={1} alignItems="center">
        <LabelsInRule labels={labels} />
        {hasLabels ? (
          <Button variant="secondary" type="button" onClick={onEditClick} size="sm">
            <Trans i18nKey="alerting.labels-field-in-form.edit-labels">Edit labels</Trans>
          </Button>
        ) : (
          <Stack direction="row" gap={2} alignItems="center">
            <Text>
              <Trans i18nKey="alerting.labels-field-in-form.no-labels-selected">No labels selected</Trans>
            </Text>
            <Button
              icon="plus"
              type="button"
              variant="secondary"
              onClick={onEditClick}
              size="sm"
              data-testid={selectors.components.AlertRules.addLabelsButton}
            >
              <Trans i18nKey="alerting.labels-field-in-form.add-labels">Add labels</Trans>
            </Button>
          </Stack>
        )}
      </Stack>
      {qualityErrors &&
        Array.from(qualityErrors, ([key, message]) => {
          const value = findLast(labels, (label) => label.key.trim() === key)?.value ?? '';
          const invalid = !value.trim();
          return (
            <Field key={key} label={key} required error={message} invalid={invalid} noMargin>
              <Input
                aria-required
                data-rule-quality-invalid={invalid || undefined}
                value={value}
                onChange={(event) => setLabelValue(key, event.currentTarget.value)}
              />
            </Field>
          );
        })}
    </Stack>
  );
}
