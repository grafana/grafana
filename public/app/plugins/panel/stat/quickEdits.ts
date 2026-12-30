import { presetsQuickEdit, type PanelQuickEdit, thresholdsQuickEdit, unitQuickEdit } from '@grafana/data';
import { t } from '@grafana/i18n';
import { BigValueColorMode, BigValueTextMode } from '@grafana/schema';

import { calculationQuickEdit } from './common';
import { type Options } from './panelcfg.gen';

/** The stat options people change most, in the order the built-in panels share; see `setQuickEdits`. */
export function getStatQuickEdits(): Array<PanelQuickEdit<Options>> {
  return [
    presetsQuickEdit(),
    thresholdsQuickEdit(),
    unitQuickEdit(),
    calculationQuickEdit(),
    {
      id: 'color',
      title: t('stat.quick-edits.color', 'Color'),
      icon: 'circle',
      optionIds: ['colorMode', 'graphMode'],
      summary: ({ options }) => ({ text: getColorModeLabel(options.colorMode) }),
    },
    {
      id: 'text',
      title: t('stat.quick-edits.text', 'Text'),
      icon: 'text-fields',
      optionIds: ['textMode', 'text.valueSize', 'text.titleSize', 'orientation'],
      // In the full editor these sit under a Text size heading, which their names rely on.
      labels: {
        'text.valueSize': t('stat.quick-edits.text-value-size', 'Value size'),
        'text.titleSize': t('stat.quick-edits.text-title-size', 'Title size'),
      },
      summary: ({ options }) => ({ text: getTextModeLabel(options.textMode) }),
    },
  ];
}

function getColorModeLabel(mode: BigValueColorMode | undefined): string {
  switch (mode) {
    case BigValueColorMode.None:
      return t('stat.color-mode-options.label-none', 'None');
    case BigValueColorMode.Background:
      return t('stat.color-mode-options.label-background-gradient', 'Background Gradient');
    case BigValueColorMode.BackgroundSolid:
      return t('stat.color-mode-options.label-background-solid', 'Background Solid');
    default:
      return t('stat.color-mode-options.label-value', 'Value');
  }
}

function getTextModeLabel(mode: BigValueTextMode | undefined): string {
  switch (mode) {
    case BigValueTextMode.Value:
      return t('stat.text-mode-options.label-value', 'Value');
    case BigValueTextMode.ValueAndName:
      return t('stat.text-mode-options.label-value-and-name', 'Value and name');
    case BigValueTextMode.Name:
      return t('stat.text-mode-options.label-name', 'Name');
    case BigValueTextMode.None:
      return t('stat.text-mode-options.label-none', 'None');
    default:
      return t('stat.text-mode-options.label-auto', 'Auto');
  }
}
