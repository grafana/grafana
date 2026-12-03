import { fieldReducers, type PanelQuickEdit, thresholdsQuickEdit } from '@grafana/data';
import { t } from '@grafana/i18n';
import { TableCellDisplayMode } from '@grafana/schema';

import { type FieldConfig, type Options } from './panelcfg.gen';

/** The table options people change most, most changed first. */
export function getTableQuickEdits(): Array<PanelQuickEdit<Options, FieldConfig>> {
  return [
    {
      id: 'columns',
      title: t('table.quick-edits.columns', 'Columns'),
      icon: 'columns',
      optionIds: ['custom.filterable', 'custom.align', 'custom.wrapText', 'custom.width'],
    },
    thresholdsQuickEdit(),
    {
      id: 'table',
      title: t('table.quick-edits.table', 'Table'),
      icon: 'table',
      optionIds: ['enablePagination', 'pageSize', 'cellHeight', 'showHeader'],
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
    {
      id: 'cell-type',
      title: t('table.quick-edits.cell-type', 'Cell type'),
      icon: 'square-shape',
      optionIds: ['custom.cellOptions', 'custom.inspect'],
      summary: ({ fieldConfig }) => ({ text: getCellTypeLabel(fieldConfig.defaults.custom?.cellOptions?.type) }),
    },
  ];
}

function getCellTypeLabel(type: TableCellDisplayMode | undefined): string {
  switch (type) {
    case TableCellDisplayMode.ColorText:
      return t('table.cell-types.color-text', 'Colored text');
    case TableCellDisplayMode.ColorBackground:
      return t('table.cell-types.color-background', 'Colored background');
    case TableCellDisplayMode.DataLinks:
      return t('table.cell-types.data-links', 'Data links');
    case TableCellDisplayMode.Gauge:
      return t('table.cell-types.gauge', 'Gauge');
    case TableCellDisplayMode.Sparkline:
      return t('table.cell-types.sparkline', 'Sparkline');
    case TableCellDisplayMode.JSONView:
      return t('table.cell-types.json', 'JSON View');
    case TableCellDisplayMode.Pill:
      return t('table.cell-types.pill', 'Pill');
    case TableCellDisplayMode.Markdown:
      return t('table.cell-types.markdown', 'Markdown + HTML');
    case TableCellDisplayMode.Image:
      return t('table.cell-types.image', 'Image');
    case TableCellDisplayMode.Actions:
      return t('table.cell-types.actions', 'Actions');
    default:
      return t('table.cell-types.auto', 'Auto');
  }
}
