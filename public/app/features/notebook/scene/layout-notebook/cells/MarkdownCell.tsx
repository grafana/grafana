import { css, cx } from '@emotion/css';
import DangerouslySetHtmlContent from 'dangerously-set-html-content';
import { lazy, Suspense } from 'react';

import { type GrafanaTheme2, renderTextPanelMarkdown } from '@grafana/data';
import { t } from '@grafana/i18n';
import { LoadingPlaceholder, useStyles2 } from '@grafana/ui';
import { type CellContentKind } from 'app/features/notebook/types';

import { useFocusExtension } from './focusExtension';
import { headingBoldWeight, headingStyles } from './markdownHeadingStyles';

const MarkdownCellEditor = lazy(() =>
  import(/* webpackChunkName: "notebook-markdown-editor" */ './MarkdownCellEditor').then((m) => ({
    default: m.MarkdownCellEditor,
  }))
);

export interface MarkdownCellProps {
  content: CellContentKind;
  isEditing: boolean;
  autoFocus?: boolean;
  focusRequestId?: number;
  caretOffset?: number;
  /** Which edge of the cell to reveal on that same grant — see useFocusExtension's own doc comment. */
  scrollAlign?: ScrollLogicalPosition;
  onChange: (content: CellContentKind) => void;
  placeholder?: string;
  onSubmit?: (remainder: string, marker?: string) => void;
  /** ArrowUp/ArrowDown once the caret has nowhere further to go inside this cell. See navigationKeymap. */
  onNavigate?: (direction: 'up' | 'down') => void;
  /** Backspace while this cell's document is empty — the layout removes the cell and moves the caret. */
  onBackspace?: () => void;
}

export function MarkdownCell({
  content,
  isEditing,
  autoFocus,
  focusRequestId,
  caretOffset,
  scrollAlign,
  onChange,
  placeholder,
  onSubmit,
  onNavigate,
  onBackspace,
}: MarkdownCellProps) {
  const styles = useStyles2(getStyles);
  const focusExtension = useFocusExtension({
    autoFocus,
    isEditing,
    focusRequestId,
    caretOnFocus: caretOffset,
    scrollAlign,
  });

  if (content.kind !== 'Markdown') {
    return null;
  }

  if (!isEditing) {
    const html = renderTextPanelMarkdown(content.spec.text);
    if (!html) {
      return null;
    }
    return <DangerouslySetHtmlContent html={html} className={cx('markdown-html', styles.markdown)} />;
  }

  return (
    <Suspense fallback={<LoadingPlaceholder text={t('notebook.cell.markdown.loading-editor', 'Loading editor')} />}>
      <MarkdownCellEditor
        content={content}
        onChange={onChange}
        placeholder={placeholder}
        onSubmit={onSubmit}
        onNavigate={onNavigate}
        onBackspace={onBackspace}
        focusExtension={focusExtension}
      />
    </Suspense>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  markdown: css({
    // A table wider than the cell scrolls inside it, instead of making the whole page wider than the screen.
    overflowX: 'auto',
    'h1, h2, h3, h4, h5, h6': {
      marginTop: theme.spacing(2),
      marginBottom: theme.spacing(1),
    },
    '& > :first-child': {
      marginTop: 0,
    },
    h1: headingStyles(theme.typography.h1),
    h2: {
      ...headingStyles(theme.typography.h2),
      paddingBottom: theme.spacing(1),
      borderBottom: `1px solid ${theme.colors.border.weak}`,
    },
    h3: headingStyles(theme.typography.h3),
    h4: headingStyles(theme.typography.h4),
    'h1 strong, h1 b': { fontWeight: headingBoldWeight(theme.typography.h1, theme.typography) },
    'h2 strong, h2 b': { fontWeight: headingBoldWeight(theme.typography.h2, theme.typography) },
    'h3 strong, h3 b': { fontWeight: headingBoldWeight(theme.typography.h3, theme.typography) },
    'h4 strong, h4 b': { fontWeight: headingBoldWeight(theme.typography.h4, theme.typography) },
    'h5 strong, h5 b': { fontWeight: headingBoldWeight(theme.typography.h5, theme.typography) },
    'h6 strong, h6 b': { fontWeight: headingBoldWeight(theme.typography.h6, theme.typography) },
    p: { marginBottom: theme.spacing(1) },
    blockquote: {
      margin: theme.spacing(1, 0),
      padding: theme.spacing(0.5, 2),
      borderLeft: `3px solid ${theme.colors.border.strong}`,
      color: theme.colors.text.secondary,
    },
    code: {
      background: theme.colors.background.secondary,
      padding: theme.spacing(0.25, 0.5),
      borderRadius: theme.shape.radius.default,
      fontFamily: theme.typography.fontFamilyMonospace,
      fontSize: theme.typography.bodySmall.fontSize,
    },
    '& :not(pre) > code': {
      whiteSpace: 'normal',
      overflowWrap: 'anywhere',
    },
    pre: {
      background: theme.colors.background.secondary,
      padding: theme.spacing(1),
      borderRadius: theme.shape.radius.default,
      overflow: 'auto',
      code: { background: 'none', padding: 0 },
    },
    hr: {
      border: 'none',
      borderTop: `1px solid ${theme.colors.border.weak}`,
      margin: theme.spacing(2, 0),
    },
  }),
});
