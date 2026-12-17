import { type PanelQuickEdit } from '@grafana/data';
import { t } from '@grafana/i18n';

import { getStatQuickEdits } from '../quickEdits';

import { mapLegacyTextMode } from './label';
import { type StatV2Options } from './types';

/** The v1 quick edits, with the Text edit offering the label options in place of the removed text mode. */
export function getStatV2QuickEdits(): Array<PanelQuickEdit<StatV2Options>> {
  return getStatQuickEdits().map((edit) => (edit.id === 'text' ? labelQuickEdit(edit) : edit));
}

function labelQuickEdit(edit: PanelQuickEdit<StatV2Options>): PanelQuickEdit<StatV2Options> {
  return {
    ...edit,
    optionIds: ['showLabel', 'labelText', ...edit.optionIds.filter((id) => id !== 'textMode')],
    labels: {
      ...edit.labels,
      showLabel: t('stat.quick-edits.show-label', 'Show label'),
      labelText: t('stat.quick-edits.label-text', 'Label text'),
    },
    summary: ({ options }) => ({ text: getLabelSummary(options) }),
  };
}

function getLabelSummary({ showLabel, labelText, textMode }: StatV2Options): string {
  // The saved text mode only counts until showLabel is saved, as in resolveLabel.
  const shown = showLabel ?? mapLegacyTextMode(textMode);
  if (!shown) {
    return t('stat.quick-edits.label-hidden', 'No label');
  }
  return labelText?.trim() || t('stat.quick-edits.label-from-data', 'Label from data');
}
