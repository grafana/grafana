import { renderTextPanelMarkdown, textUtil, type DataFrame, type FilteredMarkup } from '@grafana/data';
import { type CodeMirrorEditorLanguage, type CodeMirrorThemeOverrides } from '@grafana/ui/unstable';

import { CodeLanguage, TextMode } from '../panelcfg.gen';

export const EMPTY_CONTENT = ' ';

export const TRANSPARENT_EDITOR_THEME: CodeMirrorThemeOverrides = {
  '&': { backgroundColor: 'transparent' },
  '.cm-gutters': { backgroundColor: 'transparent' },
};

export function getCurrentFrameIndex(frames: DataFrame[], options: { frameIndex?: number }) {
  const frameIndex = options.frameIndex ?? 0;
  return frameIndex > 0 && frameIndex < frames.length ? frameIndex : 0;
}

export function getInterpolateFormat(mode: TextMode, codeLanguage?: CodeLanguage): 'json' | 'html' | 'raw' {
  if (mode !== TextMode.Code) {
    return 'html';
  }

  return codeLanguage === CodeLanguage.Json ? 'json' : 'raw';
}

/** Shared by the panel and the edit-time preview so they can't diverge. */
export function transformContent(mode: TextMode, content: string, disableSanitizeHtml: boolean): string {
  return transformContentWithReport(mode, content, disableSanitizeHtml).html;
}

/**
 * transformContent, plus the tags and attributes the sanitizer removed, for the edit-mode diagnostic.
 * Markdown is rendered unsanitized and then sanitized here, which is what renderTextPanelMarkdown does.
 */
export function transformContentWithReport(
  mode: TextMode,
  content: string,
  disableSanitizeHtml: boolean
): { html: string; filtered: FilteredMarkup[] } {
  let html = content;
  let filtered: FilteredMarkup[] = [];

  switch (mode) {
    case TextMode.Code:
      break;
    case TextMode.HTML:
      if (!disableSanitizeHtml) {
        ({ html, filtered } = textUtil.sanitizeTextPanelContentWithReport(content));
      }
      break;
    case TextMode.Markdown:
    default:
      html = renderTextPanelMarkdown(content, { noSanitize: true });
      if (!disableSanitizeHtml) {
        ({ html, filtered } = textUtil.sanitizeTextPanelContentWithReport(html));
      }
  }

  return { html: html || EMPTY_CONTENT, filtered };
}

/** Maps the panel's CodeLanguage option to CodeMirrorEditor's lazy-loaded language names. */
export function getCodeMirrorLanguage(codeLanguage?: CodeLanguage): CodeMirrorEditorLanguage | undefined {
  switch (codeLanguage) {
    case CodeLanguage.Go:
      return 'go';
    case CodeLanguage.Html:
      return 'html';
    case CodeLanguage.Json:
      return 'json';
    case CodeLanguage.Markdown:
      return 'markdown';
    case CodeLanguage.Sql:
      return 'sql';
    case CodeLanguage.Typescript:
      return 'typescript';
    case CodeLanguage.Xml:
      return 'xml';
    case CodeLanguage.Yaml:
      return 'yaml';
    case CodeLanguage.Plaintext:
    default:
      return undefined;
  }
}
