import { presetsQuickEdit, type PanelQuickEdit, type SelectableValue, thresholdsQuickEdit } from '@grafana/data';
import { t } from '@grafana/i18n';
import { commonOptionsBuilder } from '@grafana/ui';

import { calculationQuickEdit } from '../stat/common';

import { getDisplayModeOptions, getTextModeOptions } from './options';
import { defaultOptions, type Options } from './panelcfg.gen';

/** The bar gauge options people change most, in the order the built-in panels share; see `setQuickEdits`. */
export function getBarGaugeQuickEdits(): Array<PanelQuickEdit<Options>> {
  return [
    presetsQuickEdit(),
    thresholdsQuickEdit(),
    calculationQuickEdit(),
    {
      id: 'display',
      title: t('bargauge.quick-edits.display', 'Display'),
      icon: 'graph-bar',
      optionIds: ['displayMode', 'color', 'valueMode', 'showUnfilled'],
      summary: ({ options }) => ({
        text: getLabel(getDisplayModeOptions(), options.displayMode ?? defaultOptions.displayMode),
      }),
    },
    {
      id: 'layout',
      title: t('bargauge.quick-edits.layout', 'Layout'),
      icon: 'gf-layout-simple',
      // Bar sizes come last, as they show only once the bar size is Manual.
      optionIds: ['orientation', 'namePlacement', 'sizing', 'minVizWidth', 'minVizHeight', 'maxVizHeight'],
    },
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
      summary: ({ options }) => ({
        text: getLabel(getTextModeOptions(), options.textMode ?? defaultOptions.textMode),
      }),
    },
    commonOptionsBuilder.legendQuickEdit(),
  ];
}

function getLabel<T>(options: Array<SelectableValue<T>>, value: T): string {
  return options.find((option) => option.value === value)?.label ?? String(value);
}
