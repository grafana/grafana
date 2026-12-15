import { fieldReducers, type PanelQuickEdit, thresholdsQuickEdit } from '@grafana/data';
import { t } from '@grafana/i18n';
import { TableCellDisplayMode } from '@grafana/schema';

import { getCellDisplayModeOptions } from './TableCellOptionEditor';
import { type FieldConfig, type Options } from './panelcfg.gen';

/** The table options people change most, in the order the built-in panels share; see `setQuickEdits`. */
export function getTableQuickEdits(): Array<PanelQuickEdit<Options, FieldConfig>> {
  return [
    thresholdsQuickEdit(),
    {
      id: 'table',
      title: t('table.quick-edits.table', 'Table'),
      icon: 'table',
      optionIds: ['enablePagination', 'pageSize', 'cellHeight', 'showHeader'],
    },
    {
      id: 'columns',
      title: t('table.quick-edits.columns', 'Columns'),
      icon: 'columns',
      optionIds: ['custom.filterable', 'custom.align', 'custom.wrapText', 'custom.width'],
    },
    {
      id: 'cell-type',
      title: t('table.quick-edits.cell-type', 'Cell type'),
      icon: 'square-shape',
      optionIds: ['custom.cellOptions', 'custom.inspect'],
      summary: ({ fieldConfig }) => {
        const type = fieldConfig.defaults.custom?.cellOptions?.type ?? TableCellDisplayMode.Auto;
        const option = getCellDisplayModeOptions().find((o) => o.value === type);
        return { text: option?.label ?? type };
      },
    },
    {
      id: 'footer',
      title: t('table.quick-edits.footer', 'Footer'),
      icon: 'calculator-alt',
      optionIds: ['custom.footer.reducers'],
      summary: ({ fieldConfig }) => {
        const reducers = fieldConfig.defaults.custom?.footer?.reducers ?? [];
        if (!reducers.length) {
          return { text: t('table.quick-edits.footer-none', 'None') };
        }
        return { text: reducers.map((id) => fieldReducers.getIfExists(id)?.name ?? id).join(', ') };
      },
    },
  ];
}
