import { showPanel } from '@codemirror/view';
import { css, cx } from '@emotion/css';
import { lazy, Suspense, useMemo, useRef, useState, type ReactElement, type ReactNode, type Ref } from 'react';
import { createPortal } from 'react-dom';
import { useDebounce, useMeasure } from 'react-use';

import { type DataFrame, type GrafanaTheme2, type InterpolateFunction, type VariableSuggestion } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Alert, Button, Dropdown, Icon, Menu, RadioButtonGroup, Stack, useStyles2, useTheme2 } from '@grafana/ui';
import { InternalCodeMirrorEditor as CodeMirrorEditor } from '@grafana/ui/internal';
import { type CodeMirrorEditorLanguage } from '@grafana/ui/unstable';
import config from 'app/core/config';

import { CodeLanguage, defaultCodeLanguage, type RenderMode, TextMode } from '../../panelcfg.gen';
import { TextNGCodeView } from '../TextNGCodeView';
import { TextNGHtmlView } from '../TextNGHtmlView';
import { TextNGTruncationNotice } from '../TextNGTruncationNotice';
import { type TextSandboxProps } from '../TextSandbox';
import { getFieldNames } from '../handlebars';
import { catchTemplateError, interpolateTemplate, type RenderedContent, type RowWindow } from '../renderContent';
import { getInterpolateFormat, transformContent, getCodeMirrorLanguage, TRANSPARENT_EDITOR_THEME } from '../utils';

import { type ScriptFile } from './QuickJSFileEditor';
import { TextNGEditorFooter } from './TextNGEditorFooter';
import { TextNGFeedbackButton } from './TextNGFeedbackButton';
import { TextNGFormatToolbar } from './TextNGFormatToolbar';
import { displayCompletion } from './displayCompletion';
import { getEditorLayoutStyles } from './editorLayout';
import { reducerCompletion, variableCompletionOptions } from './variableCompletion';
import { type ViewMode } from './viewMode';

const QuickJSFileEditor = lazy(() => import('./QuickJSFileEditor').then((m) => ({ default: m.QuickJSFileEditor })));
const files = [
  { value: 'template', label: 'Template' },
  { value: 'beforeRender', label: 'Before render TS/JS' },
  { value: 'afterRender', label: 'After render TS/JS' },
  { value: 'customCSS', label: 'CSS' },
] as const;

export const PREVIEW_TEST_ID = 'TextNGEditor-preview';

/** Options the editor owns, always sent together with the current content. */
export interface TextNGEditorChange {
  content: string;
  mode?: TextMode;
  codeLanguage?: CodeLanguage;
  showLineNumbers?: boolean;
}

export type EditorFile = 'template' | ScriptFile;

export interface TextNGEditorProps {
  guestPreview?: RenderedContent;
  beforeRender?: string;
  afterRender?: string;
  initialFile?: EditorFile;
  onSelectFile?: (file: EditorFile) => void;
  customCSS?: string;
  renderedCSS?: string;
  onFileChange?: (file: ScriptFile, value: string) => void;
  content: string;
  mode: TextMode;
  showLineNumbers: boolean;
  codeLanguage?: CodeLanguage;
  renderMode?: RenderMode;
  rowWindow?: RowWindow;
  frameSelector?: ReactNode;
  pagination?: ReactNode;
  previewRef?: Ref<HTMLDivElement>;
  series?: DataFrame[];
  replaceVariables: InterpolateFunction;
  suggestions?: VariableSuggestion[];
  onChange: (change: TextNGEditorChange) => void;
  /** Held by the panel so a frame-count change, which remounts this editor, cannot reset it. */
  view: ViewMode;
  onViewChange: (view: ViewMode) => void;
  /** Mirrors the panel's transparent background option. */
  transparent?: boolean;
  /** Whether the panel has a title set. */
  hasTitle?: boolean;
  consent?: TextSandboxProps['consent'];
}

const getLanguageLabels = (): Record<CodeLanguage, string> => ({
  [CodeLanguage.Go]: 'Go',
  [CodeLanguage.Html]: 'HTML',
  [CodeLanguage.Json]: 'JSON',
  [CodeLanguage.Markdown]: 'Markdown',
  [CodeLanguage.Plaintext]: t('textng.editor.language-plaintext', 'Plain text'),
  [CodeLanguage.Sql]: 'SQL',
  [CodeLanguage.Typescript]: 'TypeScript',
  [CodeLanguage.Xml]: 'XML',
  [CodeLanguage.Yaml]: 'YAML',
});

const COMMIT_DEBOUNCE_MS = 250;
// Markdown, sanitization and the innerHTML reparse cost tens of milliseconds on
// a large document, so the preview trails typing.
const PREVIEW_DEBOUNCE_MS = 150;

export function TextNGEditor({
  guestPreview,
  beforeRender,
  afterRender,
  initialFile = 'template',
  onSelectFile,
  customCSS,
  renderedCSS,
  onFileChange,
  content,
  mode,
  showLineNumbers,
  codeLanguage,
  renderMode,
  rowWindow,
  frameSelector,
  pagination,
  previewRef,
  series,
  replaceVariables,
  suggestions,
  onChange,
  view,
  onViewChange,
  transparent,
  hasTitle,
  consent,
}: TextNGEditorProps) {
  const [selectedFile, setSelectedFile] = useState<EditorFile>(initialFile);
  const supportsFiles = Boolean(guestPreview) && mode === TextMode.HTML;
  const [panelHost] = useState(() => document.createElement('div'));
  const toolbarPanel = useMemo(() => showPanel.of(() => ({ dom: panelHost, top: true })), [panelHost]);
  const templateExtensions = useMemo(() => (mode === TextMode.Code ? [] : [toolbarPanel]), [mode, toolbarPanel]);
  const file = supportsFiles ? selectedFile : 'template';
  const theme = useTheme2();
  const styles = useStyles2(getStyles);
  // Measured on a wrapper the pane sizes, which the frame cannot resize, so the fill cannot feed back.
  const [previewFillRef, { height: previewFillHeight }] = useMeasure<HTMLDivElement>();

  const [draft, setDraft] = useState(content);
  // a blur can fire before React re-renders with the new draft.
  const draftRef = useRef(content);
  const committedContent = useRef(content);
  const editorContainerRef = useRef<HTMLDivElement | null>(null);

  // Trails `draft`, except where waiting would show something stale.
  const [previewSource, setPreviewSource] = useState(content);

  const [prevContent, setPrevContent] = useState(content);
  if (content !== prevContent) {
    setPrevContent(content);
    if (content !== committedContent.current) {
      committedContent.current = content;
      draftRef.current = content;
      setDraft(content);
      setPreviewSource(content);
    }
  }

  const [prevView, setPrevView] = useState(view);
  if (prevView !== view) {
    setPrevView(view);
    setPreviewSource(draftRef.current);
  }

  const handleDraftChange = (next: string) => {
    draftRef.current = next;
    setDraft(next);
  };

  const commitDraft = () => {
    const next = draftRef.current;
    if (next !== committedContent.current) {
      committedContent.current = next;
      onChange({ content: next });
    }
  };

  // Carries the pending draft, so the single options update cannot drop it.
  const changeOption = (change: Omit<TextNGEditorChange, 'content'>) => {
    committedContent.current = draftRef.current;
    onChange({ ...change, content: draftRef.current });
  };

  // No unmount flush: exits blur (and commit) first, and flushing here could
  // overwrite externally reverted options (e.g. Discard).
  useDebounce(commitDraft, COMMIT_DEBOUNCE_MS, [draft]);

  useDebounce(() => setPreviewSource(draftRef.current), PREVIEW_DEBOUNCE_MS, [draft]);

  const format = getInterpolateFormat(mode, codeLanguage);
  const showPreview = view !== 'write';

  const {
    content: interpolatedContent,
    error: interpreterError,
    truncated: interpreterTruncated,
  } = useMemo(
    () =>
      catchTemplateError(() =>
        showPreview && !guestPreview
          ? interpolateTemplate(
              { content: previewSource, mode, series, renderMode, rowWindow, format },
              replaceVariables
            )
          : { content: '', truncated: false }
      ),
    [guestPreview, showPreview, previewSource, mode, series, renderMode, rowWindow, format, replaceVariables]
  );

  const previewError = guestPreview ? guestPreview.error : interpreterError;
  const truncated = guestPreview?.truncated ?? interpreterTruncated;
  const previewHtml = useMemo(
    () =>
      guestPreview
        ? guestPreview.content
        : mode === TextMode.Code
          ? ''
          : transformContent(mode, interpolatedContent, config.disableSanitizeHtml),
    [guestPreview, mode, interpolatedContent]
  );

  let editorLanguage: CodeMirrorEditorLanguage | undefined;
  if (mode === TextMode.Markdown) {
    editorLanguage = getCodeMirrorLanguage(CodeLanguage.Markdown);
  } else if (mode === TextMode.HTML) {
    editorLanguage = getCodeMirrorLanguage(CodeLanguage.Html);
  } else if (mode === TextMode.Code) {
    editorLanguage = getCodeMirrorLanguage(codeLanguage);
  }

  const fieldNames = useMemo(() => {
    const frames = series ?? [];
    return Array.from(new Set(frames.flatMap((frame) => getFieldNames(frame, frames))));
  }, [series]);

  const completionSources = useMemo(() => {
    return mode === TextMode.Code ? [reducerCompletion] : [reducerCompletion, displayCompletion(fieldNames)];
  }, [fieldNames, mode]);

  const basicSetup = useMemo(
    () => ({ lineNumbers: mode === TextMode.Code ? showLineNumbers : false }),
    [mode, showLineNumbers]
  );

  const viewOptions = [
    { label: t('textng.editor.view-preview', 'Preview'), value: 'preview' as const },
    { label: t('textng.editor.view-split', 'Split'), value: 'split' as const },
    { label: t('textng.editor.view-write', 'Write'), value: 'write' as const },
  ];

  const modeLabels: Record<TextMode, string> = {
    [TextMode.Markdown]: t('textng.editor.mode-markdown', 'Markdown'),
    [TextMode.HTML]: t('textng.editor.mode-html', 'HTML'),
    [TextMode.Code]: t('textng.editor.mode-code', 'Code'),
  };
  const languageLabels = getLanguageLabels();
  const languageOptions = Object.values(CodeLanguage).map((value) => ({ value, label: languageLabels[value] }));

  const language = codeLanguage ?? defaultCodeLanguage;
  const modeValue = mode === TextMode.Code ? `${modeLabels[mode]} · ${languageLabels[language]}` : modeLabels[mode];

  const renderModeMenu = () => (
    <Menu>
      {[TextMode.Markdown, TextMode.HTML].map((value) => (
        <Menu.Item
          key={value}
          className={styles.pickerMenuItem}
          label={modeLabels[value]}
          role="menuitemradio"
          ariaChecked={value === mode}
          active={value === mode}
          onClick={() => changeOption({ mode: value })}
        />
      ))}
      <Menu.Item
        className={styles.pickerMenuItem}
        label={modeLabels[TextMode.Code]}
        active={mode === TextMode.Code}
        childItems={languageOptions.map((option) => (
          <Menu.Item
            key={option.value}
            className={styles.pickerMenuItem}
            label={option.label}
            role="menuitemradio"
            ariaChecked={mode === TextMode.Code && option.value === language}
            active={mode === TextMode.Code && option.value === language}
            onClick={() => changeOption({ mode: TextMode.Code, codeLanguage: option.value })}
          />
        ))}
      />
    </Menu>
  );

  const showEditor = view !== 'preview';
  const isCode = mode === TextMode.Code;
  const footerPagination = showPreview ? pagination : null;
  const truncationNotice = truncated ? <TextNGTruncationNotice /> : null;

  const renderOutput = (testId: string) => {
    if (previewError) {
      return <Alert severity="error" title={previewError} data-testid={testId} />;
    }

    return isCode ? (
      <div className={styles.fullHeight} data-testid={testId}>
        <TextNGCodeView
          content={guestPreview?.content ?? interpolatedContent}
          language={codeLanguage}
          showLineNumbers={showLineNumbers}
          transparent={transparent}
        />
      </div>
    ) : (
      <div ref={previewFillRef} className={styles.fullHeight}>
        <TextNGHtmlView
          html={previewHtml}
          interactions={guestPreview?.interactions}
          customCSS={guestPreview ? renderedCSS : undefined}
          hasData={Boolean(guestPreview || series?.length)}
          minHeight={previewFillHeight}
          consent={consent}
          className={cx('markdown-html', styles.fullHeight)}
          testId={testId}
        />
      </div>
    );
  };

  return (
    <div className={styles.wrapper} data-testid="TextNGEditor">
      <div className={cx(styles.toolbar, !hasTitle && styles.toolbarRowGuard)}>
        <Stack gap={1} alignItems="center" wrap="wrap" minHeight={theme.components.height.md}>
          <RadioButtonGroup options={viewOptions} value={view} onChange={onViewChange} size="sm" />
          <div className={styles.pickers}>
            <ToolbarPicker
              label={t('textng.editor.mode-picker-label', 'Mode')}
              value={modeValue}
              ariaLabel={t('textng.editor.aria-label-mode', 'Text mode: {{mode}}', { mode: modeValue })}
              menu={renderModeMenu}
            />
          </div>
          <TextNGFeedbackButton />
        </Stack>
      </div>

      <div className={cx(styles.body, view === 'split' && styles.splitBody)}>
        {showEditor && (
          // Outside interactions (Save, Apply, Back) blur the editor on mousedown,
          // so a pending draft is committed before anything reads the options.
          // Escape stays here so it arms CodeMirror's Escape-then-Tab focus exit
          // instead of reaching the global handler that leaves panel edit.
          // eslint-disable-next-line jsx-a11y/no-static-element-interactions
          <div
            ref={editorContainerRef}
            className={cx(styles.pane, styles.editorPane)}
            onBlur={commitDraft}
            onKeyDown={(event) => event.key === 'Escape' && event.stopPropagation()}
          >
            {mode !== TextMode.Code &&
              createPortal(
                <div className={styles.editorToolbar}>
                  {file === 'template' && <TextNGFormatToolbar mode={mode} editorContainerRef={editorContainerRef} />}
                  {supportsFiles && (
                    <div className={styles.filePicker}>
                      <ToolbarPicker
                        label={t('textng.editor.file-picker-label', 'File')}
                        value={files.find((option) => option.value === file)?.label ?? 'Template'}
                        ariaLabel={t('textng.editor.edit-file', 'Edit file')}
                        menu={() => (
                          <Menu>
                            {files.map((option) => (
                              <Menu.Item
                                key={option.value}
                                label={option.label}
                                className={styles.pickerMenuItem}
                                role="menuitemradio"
                                ariaChecked={file === option.value}
                                active={file === option.value}
                                onClick={() => {
                                  setSelectedFile(option.value);
                                  onSelectFile?.(option.value);
                                }}
                              />
                            ))}
                          </Menu>
                        )}
                      />
                    </div>
                  )}
                </div>,
                panelHost
              )}
            {file !== 'template' && onFileChange ? (
              <Suspense fallback={null}>
                <QuickJSFileEditor
                  key={file}
                  file={file}
                  filePanel={toolbarPanel}
                  value={{ beforeRender, afterRender, customCSS }[file] ?? ''}
                  onChange={onFileChange}
                />
              </Suspense>
            ) : (
              <CodeMirrorEditor
                value={draft}
                onChange={handleDraftChange}
                language={editorLanguage}
                variableSuggestions={suggestions}
                variableCompletionOptions={variableCompletionOptions}
                publicCompletionSources={completionSources}
                extensions={templateExtensions}
                lineWrapping
                basicSetup={basicSetup}
                height="100%"
                aria-label={
                  guestPreview
                    ? t('textng.editor.template-file', 'Template')
                    : t('textng.editor.aria-label-content', 'Text content')
                }
                theme={transparent ? TRANSPARENT_EDITOR_THEME : undefined}
              />
            )}
          </div>
        )}
        {showPreview && (
          <div
            ref={previewRef}
            className={cx(
              styles.pane,
              styles.previewPane,
              !transparent && styles.previewPaneOpaque,
              !isCode && styles.htmlPreviewPane
            )}
          >
            {renderOutput(PREVIEW_TEST_ID)}
          </div>
        )}
      </div>

      {(isCode || frameSelector || footerPagination || truncationNotice) && (
        <TextNGEditorFooter
          showLineNumbersSwitch={isCode}
          showLineNumbers={showLineNumbers}
          onShowLineNumbersChange={(next) => changeOption({ showLineNumbers: next })}
          frameSelector={frameSelector}
          pagination={footerPagination}
          notice={truncationNotice}
        />
      )}
    </div>
  );
}

function ToolbarPicker({
  label,
  value,
  ariaLabel,
  menu,
}: {
  label: string;
  value: string;
  ariaLabel: string;
  menu: () => ReactElement;
}) {
  const styles = useStyles2(getStyles);
  return (
    <Dropdown placement="bottom-end" overlay={menu}>
      <Button fill="text" size="sm" variant="secondary" aria-label={ariaLabel}>
        <Stack direction="row" alignItems="center" gap={0.5}>
          <span className={styles.pickerLabel}>{label}</span>
          {value}
          <Icon name="angle-down" />
        </Stack>
      </Button>
    </Dropdown>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  ...getEditorLayoutStyles(theme),
  // On short panels, scroll wrapped controls so they cannot crowd out the editor and preview.
  toolbar: css({
    maxHeight: '40%',
    minHeight: theme.components.height.md,
    overflowY: 'auto',
  }),
  // Clears PanelChrome's floating drag/menu widget, shown here when the panel has no title.
  toolbarRowGuard: css({
    paddingRight: theme.spacing(12),
  }),
  filePicker: css({ marginInlineStart: 'auto' }),
  editorToolbar: css({
    display: 'flex',
    minHeight: theme.spacing(theme.components.height.md + 1),
    alignItems: 'center',
    gap: theme.spacing(0.5),
    padding: theme.spacing(0.5, 1),
  }),
  pickers: css({
    display: 'flex',
    gap: theme.spacing(1),
    marginLeft: 'auto',
  }),
  pickerMenuItem: css({
    fontSize: theme.typography.bodySmall.fontSize,
  }),
  pickerLabel: css({
    color: theme.colors.text.secondary,
  }),
  fullHeight: css({
    height: '100%',
  }),
});
