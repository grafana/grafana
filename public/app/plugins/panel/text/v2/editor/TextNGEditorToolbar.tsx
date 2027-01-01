import { css } from '@emotion/css';
import { type RefObject } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { RadioButtonGroup, useStyles2 } from '@grafana/ui';

import { TextMode } from '../../panelcfg.gen';

import { type EditorFile } from './TextNGEditor';
import { TextNGFormatToolbar } from './TextNGFormatToolbar';

interface Props {
  mode: TextMode;
  file: EditorFile;
  onFileChange: (file: EditorFile) => void;
  editorContainerRef: RefObject<HTMLDivElement | null>;
}

export function TextNGEditorToolbar({ mode, file, onFileChange, editorContainerRef }: Props) {
  const styles = useStyles2(getStyles);
  if (mode === TextMode.Code) {
    return null;
  }

  const formatting = <TextNGFormatToolbar mode={mode} editorContainerRef={editorContainerRef} />;
  if (mode !== TextMode.HTML) {
    return <div className={styles.editorToolbar}>{formatting}</div>;
  }

  const files = [
    {
      value: 'template',
      label: t('textng.editor.mode-html', 'HTML'),
    },
    { value: 'css', label: t('textng.editor.css-file', 'CSS') },
  ] satisfies Array<{ value: EditorFile; label: string }>;
  return (
    <div className={styles.editorToolbar}>
      {file === 'template' && formatting}
      <div className={styles.filePicker}>
        <RadioButtonGroup
          options={files}
          value={file}
          onChange={onFileChange}
          aria-label={t('textng.editor.edit-file', 'Edit file')}
          size="sm"
        />
      </div>
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  filePicker: css({ marginInlineStart: 'auto' }),
  editorToolbar: css({
    flex: '0 1 auto',
    minHeight: 0,
    maxHeight: '40%',
    overflow: 'auto',
    fontFamily: theme.typography.fontFamily,
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(0.5),
    padding: theme.spacing(0.5, 1),
  }),
});
