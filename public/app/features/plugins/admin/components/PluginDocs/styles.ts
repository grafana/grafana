import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { getFocusStyles } from '@grafana/ui/internal';

const DOCS_CONTENT_MAX_WIDTH = 800;

export function getDocsStyles(theme: GrafanaTheme2) {
  return {
    layout: css({
      display: 'flex',
      flexDirection: 'column',
      gap: theme.spacing(2),
    }),
    navHeading: css({
      display: 'flex',
      flexDirection: 'column',
      gap: theme.spacing(0.5),
      padding: theme.spacing(0, 1),
      marginBottom: theme.spacing(1.5),
    }),
    navList: css({
      listStyle: 'none',
      margin: 0,
      padding: 0,
    }),
    navChildren: css({
      listStyle: 'none',
      margin: 0,
      paddingLeft: theme.spacing(2),
    }),
    navLink: css({
      display: 'block',
      padding: theme.spacing(0.75, 1),
      borderRadius: theme.shape.radius.default,
      color: theme.colors.text.primary,
      '&:hover': {
        background: theme.colors.action.hover,
        color: theme.colors.text.maxContrast,
      },
    }),
    navLinkActive: css({
      background: theme.colors.action.selected,
      color: theme.colors.text.maxContrast,
      fontWeight: theme.typography.fontWeightMedium,
      '&:hover': {
        background: theme.colors.action.selected,
      },
    }),
    breadcrumb: css({
      display: 'flex',
      flexWrap: 'wrap',
      alignItems: 'center',
      gap: theme.spacing(0.5),
      listStyle: 'none',
      margin: 0,
      padding: 0,
      color: theme.colors.text.secondary,
      fontSize: theme.typography.bodySmall.fontSize,
      li: {
        display: 'flex',
        alignItems: 'center',
        gap: theme.spacing(0.5),
      },
    }),
    content: css({
      minWidth: 0,
      maxWidth: DOCS_CONTENT_MAX_WIDTH,
      // doubled so the cap outranks the global `.markdown-html img` rule
      '&& img, && video': {
        display: 'block',
        maxWidth: '100%',
      },
      'h3, h4, h5, h6': {
        marginTop: theme.spacing(3),
        marginBottom: theme.spacing(1.5),
        scrollMarginTop: theme.spacing(10),
      },
      '& > *:first-child': {
        marginTop: 0,
      },
      li: {
        '& > p': {
          margin: theme.spacing(1, 0),
        },
      },
      details: {
        marginBottom: theme.spacing(2),
        padding: theme.spacing(1, 2),
        border: `1px solid ${theme.colors.border.weak}`,
        borderRadius: theme.shape.radius.default,
      },
      summary: {
        cursor: 'pointer',
        fontWeight: theme.typography.fontWeightMedium,
        '&:focus-visible': getFocusStyles(theme),
      },
      'details[open] > summary': {
        marginBottom: theme.spacing(1),
      },
      'th, td': {
        // a wide table scrolls in its wrapper rather than squeezing every column to one word
        minWidth: theme.spacing(14),
        verticalAlign: 'top',
      },
      pre: {
        margin: 0,
      },
      '.hljs-comment, .hljs-quote': {
        color: theme.colors.text.secondary,
        fontStyle: 'italic',
      },
      '.hljs-keyword, .hljs-selector-tag, .hljs-literal, .hljs-doctag': {
        color: theme.colors.tertiary.text,
      },
      '.hljs-string, .hljs-regexp, .hljs-addition': {
        color: theme.colors.success.text,
      },
      '.hljs-number, .hljs-symbol, .hljs-bullet': {
        color: theme.colors.warning.text,
      },
      '.hljs-title, .hljs-section, .hljs-type, .hljs-built_in, .hljs-name, .hljs-selector-id, .hljs-selector-class': {
        color: theme.colors.primary.text,
      },
      '.hljs-attr, .hljs-attribute, .hljs-variable, .hljs-template-variable, .hljs-params, .hljs-meta': {
        color: theme.colors.warning.text,
      },
      '.hljs-deletion': {
        color: theme.colors.error.text,
      },
      '.hljs-emphasis': {
        fontStyle: 'italic',
      },
      '.hljs-strong': {
        fontWeight: theme.typography.fontWeightBold,
      },
    }),
    preWrapper: css({
      position: 'relative',
      marginBottom: theme.spacing(2),
    }),
    copyButton: css({
      position: 'absolute',
      top: theme.spacing(1),
      right: theme.spacing(1),
    }),
    tableWrapper: css({
      overflowX: 'auto',
      marginBottom: theme.spacing(2),
      '&:focus-visible': getFocusStyles(theme),
    }),
  };
}
