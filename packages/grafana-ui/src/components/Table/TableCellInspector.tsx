import { type Field } from '@grafana/data';
import { t } from '@grafana/i18n';

import { CodeMirrorEditor } from '../CodeMirror/CodeEditorLazy';

import { TableCellInspectorDrawer } from './TableCellInspectorDrawer';
import { formatForCodeEditor, formatForPlainText, type GeometryFormatter } from './TableCellInspectorFormatters';
import { type TableCellInspectorMode } from './types';

interface TableCellInspectorProps {
  value: unknown;
  field?: Field;
  formatGeometry?: GeometryFormatter;
  plainText?: string;
  formattedText?: string;
  onDismiss: () => void;
  mode: TableCellInspectorMode;
}

export function TableCellInspector({
  value,
  field,
  formatGeometry,
  plainText = formatForPlainText(value, field, formatGeometry),
  formattedText = formatForCodeEditor(value, field, formatGeometry),
  onDismiss,
  mode,
}: TableCellInspectorProps) {
  return (
    <TableCellInspectorDrawer
      mode={mode}
      plainText={plainText}
      formattedText={formattedText}
      onDismiss={onDismiss}
      codeEditor={
        <CodeMirrorEditor
          height="500px"
          language="json"
          value={formattedText}
          onChange={() => {}}
          readOnly
          lineWrapping
          aria-label={t('grafana-ui.table.inspect-drawer-title', 'Inspect value')}
        />
      }
    />
  );
}
