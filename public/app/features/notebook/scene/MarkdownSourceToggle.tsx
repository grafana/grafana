import { t } from '@grafana/i18n';
import { RadioButtonGroup } from '@grafana/ui';

import { NotebookAnalytics } from '../analytics/main';
import { canEditNotebooks } from '../permissions';

import { type NotebookScene } from './NotebookScene';
import { useMarkdownSourceMode } from './layout-notebook/cells/markdownEditorMode';

type MarkdownEditorMode = 'preview' | 'source';

/**
 * Switches every Markdown cell between the live preview and its raw source. Only offered while
 * editing: in viewing mode the cells are rendered, so there is no source to show.
 */
export function MarkdownSourceToggle({ notebook }: { notebook: NotebookScene }) {
  const { isEditing, uid } = notebook.useState();
  const [sourceMode, setSourceMode] = useMarkdownSourceMode();

  if (!isEditing || !canEditNotebooks()) {
    return null;
  }

  const options: Array<{ label: string; value: MarkdownEditorMode; description: string }> = [
    {
      label: t('notebooks.view.markdown-mode-preview', 'Preview'),
      value: 'preview',
      description: t('notebooks.view.markdown-mode-preview-description', 'Format Markdown as you type'),
    },
    {
      label: t('notebooks.view.markdown-mode-source', 'Source'),
      value: 'source',
      description: t('notebooks.view.markdown-mode-source-description', 'Edit text blocks as raw Markdown'),
    },
  ];

  const onChange = (mode: MarkdownEditorMode) => {
    const enabled = mode === 'source';
    setSourceMode(enabled);
    NotebookAnalytics.markdownSourceModeToggled(uid ?? '', enabled);
  };

  return (
    <RadioButtonGroup
      aria-label={t('notebooks.view.markdown-mode', 'Text editing mode')}
      options={options}
      value={sourceMode ? 'source' : 'preview'}
      onChange={onChange}
    />
  );
}
