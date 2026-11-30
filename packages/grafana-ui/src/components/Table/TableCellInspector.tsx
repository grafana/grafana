import { css } from '@emotion/css';
import { useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';

import { useStyles2 } from '../../themes/ThemeContext';
import { ClipboardButton } from '../ClipboardButton/ClipboardButton';
import { CodeMirrorEditor } from '../CodeMirror/CodeEditorLazy';
import { Drawer } from '../Drawer/Drawer';
import { Stack } from '../Layout/Stack/Stack';
import { CodeEditor } from '../Monaco/CodeEditor';
import { Tab } from '../Tabs/Tab';
import { TabsBar } from '../Tabs/TabsBar';

export enum TableCellInspectorMode {
  code = 'code',
  text = 'text',
}

interface TableCellInspectorProps {
  value: unknown;
  /** The value is already laid out for display (geo, sparklines) and must not be reformatted. */
  preformatted?: boolean;
  onDismiss: () => void;
  mode: TableCellInspectorMode;
}

interface TableCellInspectorDrawerProps extends TableCellInspectorProps {
  /** Show the code view in CodeMirror instead of Monaco. */
  codeMirrorEnabled?: boolean;
}

const toString = (value: unknown): string => {
  if (typeof value === 'string') {
    return value;
  }
  return value?.toString?.() ?? '';
};

const toPlainText = (value: unknown): string => {
  if (value != null && typeof value === 'object') {
    try {
      return JSON.stringify(value);
    } catch {
      // Circular structures fall through to the string form.
    }
  }
  return toString(value);
};

/** Only the code view gets the formatted version; the plain text tab keeps the raw value. */
const formatForCodeEditor = (value: unknown): string => {
  if (value === null) {
    return 'null';
  }
  if (typeof value === 'string') {
    try {
      const parsed = JSON.parse(value);
      if (parsed != null && typeof parsed === 'object') {
        return JSON.stringify(parsed, null, 2);
      }
    } catch {
      // Not JSON, show it as it came.
    }
    return value.trim();
  }
  if (value != null && typeof value === 'object') {
    try {
      return JSON.stringify(value, null, 2);
    } catch {
      // Circular structures fall through to the string form.
    }
  }
  return toString(value);
};

export function TableCellInspector(props: TableCellInspectorProps) {
  return <TableCellInspectorDrawer {...props} />;
}

/**
 * @internal
 * Lets TableNG move the code view to CodeMirror behind `table.refresh` without
 * changing the public `TableCellInspector` props.
 */
export function TableCellInspectorDrawer({
  value,
  preformatted = false,
  onDismiss,
  mode,
  codeMirrorEnabled = false,
}: TableCellInspectorDrawerProps) {
  const [currentMode, setMode] = useState(mode);
  // The value arrives as the data source returned it: the plain text tab shows it untouched,
  // and the code view formats it only when it is JSON. Values built for display keep their
  // own layout.
  const text = preformatted ? toString(value) : formatForCodeEditor(value);
  const textOnly = toPlainText(value);
  const styles = useStyles2(getStyles);

  const tabs = [
    {
      label: 'Plain text',
      value: 'text',
    },
    {
      label: 'Code editor',
      value: 'code',
    },
  ];

  const changeTabs = () => {
    setMode(currentMode === TableCellInspectorMode.text ? TableCellInspectorMode.code : TableCellInspectorMode.text);
  };

  const tabBar = (
    <TabsBar>
      {tabs.map((t, index) => (
        <Tab key={`${t.value}-${index}`} label={t.label} active={t.value === currentMode} onChangeTab={changeTabs} />
      ))}
    </TabsBar>
  );

  return (
    <Drawer onClose={onDismiss} title={t('grafana-ui.table.inspect-drawer-title', 'Inspect value')} tabs={tabBar}>
      <Stack direction="column" gap={2}>
        <ClipboardButton
          icon="copy"
          getText={() => (currentMode === TableCellInspectorMode.code ? text : textOnly)}
          style={{ marginLeft: 'auto', width: '200px' }}
        >
          <Trans i18nKey="grafana-ui.table.copy">Copy to Clipboard</Trans>
        </ClipboardButton>
        {currentMode === 'code' && codeMirrorEnabled ? (
          <CodeMirrorEditor
            height="500px"
            language="json"
            value={text}
            onChange={() => {}}
            readOnly
            lineWrapping
            aria-label={t('grafana-ui.table.inspect-drawer-title', 'Inspect value')}
          />
        ) : currentMode === 'code' ? (
          <CodeEditor
            width="100%"
            height={500}
            language="json"
            showLineNumbers={true}
            showMiniMap={(text ? text.length : 0) > 100}
            value={text}
            readOnly={true}
            wordWrap={true}
          />
        ) : (
          <pre className={styles.textContainer}>{textOnly}</pre>
        )}
      </Stack>
    </Drawer>
  );
}

// TODO: should we have different empty styles?
const getStyles = (theme: GrafanaTheme2) => ({
  textContainer: css({
    color: theme.colors.text.secondary,
    minHeight: 42,
  }),
});
