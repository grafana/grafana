import { type PanelQuickEdit } from '@grafana/data';
import { t } from '@grafana/i18n';

import { getStatQuickEdits } from '../quickEdits';

import { resolveColorStyle } from './color/colorStyle';
import { mapLegacyTextMode } from './label';
import { type StatColorStyle, type StatV2Options } from './types';

/**
 * The v1 quick edits, with the Text edit offering the label options in place of the removed text mode and the
 * Color edit offering the color style in place of the color mode.
 */
export function getStatV2QuickEdits(): Array<PanelQuickEdit<StatV2Options>> {
  return getStatQuickEdits().map((edit) => {
    switch (edit.id) {
      case 'text':
        return labelQuickEdit(edit);
      case 'color':
        return colorQuickEdit(edit);
      default:
        return edit;
    }
  });
}

function colorQuickEdit(edit: PanelQuickEdit<StatV2Options>): PanelQuickEdit<StatV2Options> {
  return {
    ...edit,
    optionIds: edit.optionIds.map((id) => (id === 'colorMode' ? 'colorStyle' : id)),
    summary: ({ options }) => ({ text: getColorStyleLabel(resolveColorStyle(options)) }),
  };
}

function getColorStyleLabel(style: StatColorStyle): string {
  switch (style) {
    case 'solid':
      return t('stat.color-style-options.label-solid', 'Solid');
    case 'gradient':
      return t('stat.color-style-options.label-gradient', 'Gradient');
    case 'wash':
      return t('stat.color-style-options.label-wash', 'Text color and wash');
    case 'fixed':
      return t('stat.color-style-options.label-fixed', 'Fixed color');
    default:
      return t('stat.color-style-options.label-default', 'Default background');
  }
}

function labelQuickEdit(edit: PanelQuickEdit<StatV2Options>): PanelQuickEdit<StatV2Options> {
  return {
    ...edit,
    optionIds: [
      'showLabel',
      'labelText',
      'showValue',
      ...edit.optionIds.filter((id) => id !== 'textMode').map((id) => (id === 'orientation' ? 'layout' : id)),
    ],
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
