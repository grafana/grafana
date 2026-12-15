/* eslint-disable @emotion/jsx-import -- The css prop carries the panel stylesheet into the sandbox. */
import { css as cssLanguage } from '@codemirror/lang-css';
import { showPanel } from '@codemirror/view';
import { css, cx } from '@emotion/css';
import { useMergeRefs } from '@floating-ui/react';
import { useLayoutEffect, useMemo, useRef, useState, type ReactNode, type Ref } from 'react';
import { createPortal } from 'react-dom';
import { useDebounce, useMeasure } from 'react-use';

import { type DataFrame, type GrafanaTheme2, type InterpolateFunction, type VariableSuggestion } from '@grafana/data';
import { t } from '@grafana/i18n';
import {
  Alert,
  Button,
  Dropdown,
  Icon,
  Menu,
  RadioButtonGroup,
  Stack,
  useSplitter,
  useStyles2,
  useTheme2,
} from '@grafana/ui';
import { InternalCodeMirrorEditor as CodeMirrorEditor } from '@grafana/ui/internal';
import { type CodeMirrorEditorLanguage } from '@grafana/ui/unstable';
import config from 'app/core/config';

import { CodeLanguage, defaultCodeLanguage, type RenderMode, TextMode } from '../../panelcfg.gen';
import { TextNGCodeView } from '../TextNGCodeView';
import { TextNGHtmlView } from '../TextNGHtmlView';
import { TextNGTruncationNotice } from '../TextNGTruncationNotice';
import { type TextSandboxProps } from '../TextSandbox';
import { getFieldNames } from '../handlebars';
import { catchTemplateError, interpolateTemplate, MAX_CSS_CHARS, type RowWindow } from '../renderContent';
import { getInterpolateFormat, transformContent, getCodeMirrorLanguage, TRANSPARENT_EDITOR_THEME } from '../utils';

import { TextNGEditorFooter } from './TextNGEditorFooter';
import { TextNGEditorToolbar } from './TextNGEditorToolbar';
import { TextNGFeedbackButton } from './TextNGFeedbackButton';
import { displayCompletion } from './displayCompletion';
import { getEditorLayoutStyles } from './editorLayout';
import { getThemeVariableSuggestions, renderThemeCSS } from './themeVariableSuggestions';
import { reducerCompletion, variableCompletionOptions } from './variableCompletion';
import { type ViewMode } from './viewMode';

const cssExtension = cssLanguage();

export const PREVIEW_TEST_ID = 'TextNGEditor-preview';

/** Options the editor owns, always sent together with the current content. */
export interface TextNGEditorChange {
  css?: string;
  content: string;
  mode?: TextMode;
  codeLanguage?: CodeLanguage;
  showLineNumbers?: boolean;
}

export type EditorFile = 'template' | 'css';

export interface TextNGEditorProps {
  initialFile?: EditorFile;
  onFileChange?: (file: EditorFile) => void;
  css?: string;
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
  splitSize?: number;
  onSplitSizeChange?: (size: number) => void;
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
  initialFile = 'template',
  onFileChange,
  css,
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
  splitSize,
  onSplitSizeChange,
  onViewChange,
  transparent,
  hasTitle,
  consent,
}: TextNGEditorProps) {
  const theme = useTheme2();
  const themeSuggestions = useMemo(() => getThemeVariableSuggestions(theme), [theme]);
  const { containerProps, primaryProps, secondaryProps, splitterProps } = useSplitter({
    direction: 'row',
    handleSize: 'sm',
    initialSize: splitSize,
    onSizeChanged: onSplitSizeChange,
  });
  const split = view === 'split';
  const styles = useStyles2(getStyles);
  // Measured on a wrapper the pane sizes, which the frame cannot resize, so the fill cannot feed back.
  const [previewFillRef, { height: previewFillHeight }] = useMeasure<HTMLDivElement>();

  const [file, setFile] = useState(initialFile);
  const [panelHost] = useState(() => document.createElement('div'));
  const toolbarPanel = useMemo(() => showPanel.of(() => ({ dom: panelHost, top: true })), [panelHost]);
  const templateExtensions = useMemo(() => (mode === TextMode.Code ? [] : [toolbarPanel]), [mode, toolbarPanel]);
  const cssExtensions = useMemo(() => [toolbarPanel, cssExtension], [toolbarPanel]);
  const sharedEditorProps = {
    height: '100%',
    lineWrapping: true,
    theme: transparent ? TRANSPARENT_EDITOR_THEME : undefined,
    variableCompletionOptions,
  };
  const editingCss = file === 'css' && mode === TextMode.HTML;
  const [draft, setDraft] = useState(content);
  // a blur can fire before React re-renders with the new draft.
  const draftRef = useRef(content);
  const [cssDraft, setCssDraft] = useState(css);
  const cssRef = useRef(css);
  const committedCSS = useRef(css);
  const [previewCSS, setPreviewCSS] = useState(css);
  useLayoutEffect(() => {
    if (committedCSS.current !== css) {
      committedCSS.current = cssRef.current = css;
      setCssDraft(css);
      setPreviewCSS(css);
    }
  }, [css]);
  const renderedCSS = useMemo(
    () =>
      mode === TextMode.HTML && previewCSS ? renderThemeCSS(previewCSS.slice(0, MAX_CSS_CHARS), theme) : undefined,
    [mode, previewCSS, theme]
  );
  const committedContent = useRef(content);
  const editorContainerRef = useRef<HTMLDivElement | null>(null);
  const editorPaneRef = useMergeRefs([editorContainerRef, primaryProps.ref]);
  const previewPaneRef = useMergeRefs([previewRef, secondaryProps.ref]);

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
    if (next !== committedContent.current || cssRef.current !== committedCSS.current) {
      committedContent.current = next;
      committedCSS.current = cssRef.current;
      onChange({ content: next, css: cssRef.current });
    }
  };

  // Carries the pending draft, so the single options update cannot drop it.
  const changeOption = (change: Omit<TextNGEditorChange, 'content'>) => {
    committedContent.current = draftRef.current;
    committedCSS.current = cssRef.current;
    onChange({ ...change, css: cssRef.current, content: draftRef.current });
  };

  // No unmount flush: exits blur (and commit) first, and flushing here could
  // overwrite externally reverted options (e.g. Discard).
  useDebounce(commitDraft, COMMIT_DEBOUNCE_MS, [draft, cssDraft]);

  useDebounce(() => setPreviewSource(draftRef.current), PREVIEW_DEBOUNCE_MS, [draft]);

  useDebounce(() => setPreviewCSS(cssRef.current), PREVIEW_DEBOUNCE_MS, [cssDraft]);

  const format = getInterpolateFormat(mode, codeLanguage);
  const showPreview = view !== 'write';

  const {
    content: interpolatedContent,
    error: previewError,
    truncated,
  } = useMemo(
    () =>
      catchTemplateError(() =>
        showPreview
          ? interpolateTemplate(
              { content: previewSource, mode, series, renderMode, rowWindow, format },
              replaceVariables
            )
          : { content: '', truncated: false }
      ),
    [showPreview, previewSource, mode, series, renderMode, rowWindow, format, replaceVariables]
  );

  const previewHtml = useMemo(
    () => (mode === TextMode.Code ? '' : transformContent(mode, interpolatedContent, config.disableSanitizeHtml)),
    [mode, interpolatedContent]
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
          content={interpolatedContent}
          language={codeLanguage}
          showLineNumbers={showLineNumbers}
          transparent={transparent}
        />
      </div>
    ) : (
      <div ref={previewFillRef} className={styles.fullHeight}>
        <TextNGHtmlView
          html={previewHtml}
          css={renderedCSS}
          hasData={Boolean(series?.length)}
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
          <Dropdown placement="bottom-end" overlay={renderModeMenu}>
            <Button
              className={styles.modePicker}
              fill="text"
              size="sm"
              variant="secondary"
              aria-label={t('textng.editor.aria-label-mode', 'Text mode: {{mode}}', { mode: modeValue })}
            >
              <Stack direction="row" alignItems="center" gap={0.5}>
                <span className={styles.pickerLabel}>{t('textng.editor.mode-picker-label', 'Mode')}</span>
                {modeValue}
                <Icon name="angle-down" />
              </Stack>
            </Button>
          </Dropdown>
          <TextNGFeedbackButton />
        </Stack>
      </div>

      {editingCss && (
        <div>
          {t(
            'textng.editor.css-protection',
            'Adding CSS sanitizes HTML and blocks inline scripts and event handlers, including in panels without queries.'
          )}
        </div>
      )}
      {mode === TextMode.HTML && Math.max(cssDraft?.length ?? 0, renderedCSS?.length ?? 0) > MAX_CSS_CHARS && (
        <Alert
          severity="warning"
          title={t(
            'textng.editor.css-size-warning',
            'Only the first 100,000 characters of CSS are applied. This limit also applies after variable expansion.'
          )}
        />
      )}
      <div ref={containerProps.ref} className={styles.body}>
        {showEditor && (
          // Outside interactions (Save, Apply, Back) blur the editor on mousedown,
          // so a pending draft is committed before anything reads the options.
          // Escape stays here so it arms CodeMirror's Escape-then-Tab focus exit
          // instead of reaching the global handler that leaves panel edit.
          // eslint-disable-next-line jsx-a11y/no-static-element-interactions
          <div
            ref={editorPaneRef}
            id={primaryProps.id}
            style={split ? { ...primaryProps.style, minWidth: 0 } : undefined}
            className={cx(styles.pane, styles.editorPane)}
            onBlur={commitDraft}
            onKeyDown={(event) => event.key === 'Escape' && event.stopPropagation()}
          >
            {createPortal(
              <TextNGEditorToolbar
                mode={mode}
                file={file}
                editorContainerRef={editorContainerRef}
                onFileChange={(next) => {
                  setFile(next);
                  onFileChange?.(next);
                }}
              />,
              panelHost
            )}
            {editingCss ? (
              <CodeMirrorEditor
                {...sharedEditorProps}
                key="css"
                value={cssDraft ?? ''}
                onChange={(value) => {
                  cssRef.current = value;
                  setCssDraft(value);
                }}
                extensions={cssExtensions}
                variableSuggestions={themeSuggestions}
                aria-label={t('textng.editor.css-file', 'CSS')}
              />
            ) : (
              <CodeMirrorEditor
                {...sharedEditorProps}
                value={draft}
                onChange={handleDraftChange}
                language={editorLanguage}
                variableSuggestions={suggestions}
                publicCompletionSources={completionSources}
                extensions={templateExtensions}
                basicSetup={basicSetup}
                aria-label={t('textng.editor.aria-label-content', 'Text content')}
              />
            )}
          </div>
        )}
        {split && <div {...splitterProps} />}
        {showPreview && (
          <div
            ref={previewPaneRef}
            style={split ? { ...secondaryProps.style, minWidth: 0 } : undefined}
            className={cx(styles.pane, styles.previewPane, !transparent && styles.previewPaneOpaque)}
          >
            {isCode ? (
              renderOutput(PREVIEW_TEST_ID)
            ) : (
              <div className={cx(styles.previewScroller, styles.htmlPreviewPane)}>{renderOutput(PREVIEW_TEST_ID)}</div>
            )}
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
  modePicker: css({
    marginLeft: 'auto',
  }),
  pickerMenuItem: css({
    fontSize: theme.typography.bodySmall.fontSize,
  }),
  pickerLabel: css({
    color: theme.colors.text.secondary,
  }),
  previewScroller: css({ height: '100%', overflow: 'auto' }),
  fullHeight: css({
    height: '100%',
  }),
});
