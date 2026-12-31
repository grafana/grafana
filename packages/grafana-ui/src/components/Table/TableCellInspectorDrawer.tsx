import { css } from '@emotion/css';
import { type ReactNode, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';

import { useStyles2 } from '../../themes/ThemeContext';
import { ClipboardButton } from '../ClipboardButton/ClipboardButton';
import { Drawer } from '../Drawer/Drawer';
import { Stack } from '../Layout/Stack/Stack';
import { Tab } from '../Tabs/Tab';
import { TabsBar } from '../Tabs/TabsBar';

import { TableCellInspectorMode } from './types';

interface TableCellInspectorDrawerProps {
  mode: TableCellInspectorMode;
  plainText: string;
  formattedText: string;
  codeEditor?: ReactNode;
  onDismiss: () => void;
}

export function TableCellInspectorDrawer({
  mode,
  plainText,
  formattedText,
  codeEditor,
  onDismiss,
}: TableCellInspectorDrawerProps) {
  const [currentMode, setMode] = useState(mode);
  const styles = useStyles2(getStyles);
  const isCodeMode = currentMode === TableCellInspectorMode.code;
  const text = isCodeMode ? formattedText : plainText;

  const tabs = [
    {
      label: t('grafana-ui.table.inspect-plain-text-tab', 'Plain text'),
      value: TableCellInspectorMode.text,
    },
    {
      label: codeEditor
        ? t('grafana-ui.table.inspect-code-editor-tab', 'Code editor')
        : t('grafana-ui.table.inspect-formatted-tab', 'Formatted'),
      value: TableCellInspectorMode.code,
    },
  ];

  const tabBar = (
    <TabsBar>
      {tabs.map(({ label, value }) => (
        <Tab key={value} label={label} active={value === currentMode} onChangeTab={() => setMode(value)} />
      ))}
    </TabsBar>
  );

  return (
    <Drawer onClose={onDismiss} title={t('grafana-ui.table.inspect-drawer-title', 'Inspect value')} tabs={tabBar}>
      <Stack direction="column" gap={2}>
        <ClipboardButton icon="copy" getText={() => text} style={{ marginLeft: 'auto', width: '200px' }}>
          <Trans i18nKey="grafana-ui.table.copy">Copy to Clipboard</Trans>
        </ClipboardButton>
        {isCodeMode && codeEditor ? codeEditor : <pre className={styles.textContainer}>{text}</pre>}
      </Stack>
    </Drawer>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  textContainer: css({
    color: theme.colors.text.secondary,
    minHeight: 42,
    whiteSpace: 'pre-wrap',
    overflowWrap: 'anywhere',
  }),
});
