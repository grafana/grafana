import { presetsQuickEdit, type PanelQuickEdit, thresholdsQuickEdit } from '@grafana/data';
import { t } from '@grafana/i18n';
import { BarGaugeDisplayMode, BigValueTextMode } from '@grafana/schema';
import { commonOptionsBuilder } from '@grafana/ui';

import { calculationQuickEdit } from '../stat/common';

import { type Options } from './panelcfg.gen';

/** The bar gauge options people change most, most changed first. */
export function getBarGaugeQuickEdits(): Array<PanelQuickEdit<Options>> {
  return [
    presetsQuickEdit(),
    thresholdsQuickEdit(),
    {
      id: 'layout',
      title: t('bargauge.quick-edits.layout', 'Layout'),
      icon: 'gf-layout-simple',
      // Bar sizes come last, as they show only once the bar size is Manual.
      optionIds: ['orientation', 'namePlacement', 'sizing', 'minVizWidth', 'minVizHeight', 'maxVizHeight'],
    },
    {
      id: 'display',
      title: t('bargauge.quick-edits.display', 'Display'),
      icon: 'graph-bar',
      optionIds: ['displayMode', 'color', 'valueMode', 'showUnfilled'],
      summary: ({ options }) => ({ text: getDisplayModeLabel(options.displayMode) }),
    },
    calculationQuickEdit(),
    commonOptionsBuilder.legendQuickEdit(),
    {
      id: 'text',
      title: t('bargauge.quick-edits.text', 'Text'),
      icon: 'text-fields',
      optionIds: ['textMode', 'text.titleSize', 'text.valueSize'],
      // In the full editor these sit under a Text size heading, which their names rely on.
      labels: {
        'text.titleSize': t('bargauge.quick-edits.text-title-size', 'Title size'),
        'text.valueSize': t('bargauge.quick-edits.text-value-size', 'Value size'),
      },
      summary: ({ options }) => ({ text: getTextModeLabel(options.textMode) }),
    },
  ];
}

function getDisplayModeLabel(mode: BarGaugeDisplayMode | undefined): string {
  switch (mode) {
    case BarGaugeDisplayMode.Lcd:
      return t('bargauge.display-mode-options.label-retro', 'Retro LCD');
    case BarGaugeDisplayMode.Basic:
      return t('bargauge.display-mode-options.label-basic', 'Basic');
    default:
      return t('bargauge.display-mode-options.label-gradient', 'Gradient');
  }
}

function getTextModeLabel(mode: BigValueTextMode | undefined): string {
  switch (mode) {
    case BigValueTextMode.ValueAndName:
      return t('bargauge.text-mode-options.label-value-and-name', 'Value and name');
    case BigValueTextMode.Value:
      return t('bargauge.text-mode-options.label-value', 'Value');
    case BigValueTextMode.Name:
      return t('bargauge.text-mode-options.label-name', 'Name');
    case BigValueTextMode.None:
      return t('bargauge.text-mode-options.label-none', 'None');
    default:
      return t('bargauge.text-mode-options.label-auto', 'Auto');
  }
}
