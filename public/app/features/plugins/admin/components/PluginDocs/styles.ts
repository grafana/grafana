import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { getFocusStyles } from '@grafana/ui/internal';

export function getDocsStyles(theme: GrafanaTheme2) {
  const codeBackground = theme.colors.background.secondary;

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
      '&:focus-visible': getFocusStyles(theme),
    }),
    navLinkActive: css({
      background: theme.colors.action.selected,
      color: theme.colors.text.maxContrast,
      fontWeight: theme.typography.fontWeightMedium,
      '&:hover': {
        background: theme.colors.action.selected,
      },
    }),
    content: css({
      minWidth: 0,
      '& img, & video': {
        display: 'block',
        maxWidth: 'min(100%, 800px)',
        borderRadius: theme.shape.radius.default,
      },
      '& img': {
        border: `1px solid ${theme.colors.border.weak}`,
      },
      'h3, h4, h5, h6': {
        marginTop: theme.spacing(3),
        marginBottom: theme.spacing(1.5),
        scrollMarginTop: theme.spacing(10),
      },
      '& > *:first-child': {
        marginTop: 0,
      },
      'p, ul, ol, blockquote, pre, details': {
        marginBottom: theme.spacing(2),
      },
      'ul, ol': {
        paddingLeft: theme.spacing(3),
      },
      li: {
        '& > p': {
          margin: theme.spacing(1, 0),
        },
      },
      'ul.contains-task-list': {
        listStyle: 'none',
      },
      '.task-list-item > input[type="checkbox"]': {
        margin: theme.spacing(0, 1, 0, -2.5),
        verticalAlign: 'middle',
      },
      a: {
        color: theme.colors.text.link,
        '&:hover': {
          textDecoration: 'underline',
        },
        '&:focus-visible': getFocusStyles(theme),
      },
      blockquote: {
        margin: theme.spacing(0, 0, 2),
        padding: theme.spacing(0.5, 2),
        borderLeft: `4px solid ${theme.colors.border.medium}`,
        color: theme.colors.text.secondary,
      },
      hr: {
        border: 'none',
        borderTop: `1px solid ${theme.colors.border.medium}`,
        margin: theme.spacing(3, 0),
      },
      'p > code, li > code, td > code, th > code, h3 > code, h4 > code, h5 > code, h6 > code': {
        padding: theme.spacing(0.25, 0.5),
        background: codeBackground,
        border: `1px solid ${theme.colors.border.weak}`,
        borderRadius: theme.shape.radius.default,
        fontSize: '0.9em',
      },
      details: {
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
      'table, th, td': {
        border: `1px solid ${theme.colors.border.weak}`,
        borderCollapse: 'collapse',
      },
      table: {
        width: '100%',
      },
      th: {
        background: theme.colors.background.secondary,
        textAlign: 'left',
      },
      'th, td': {
        // a wide table scrolls in its wrapper rather than squeezing every column to one word
        minWidth: theme.spacing(14),
        padding: theme.spacing(0.5, 1),
        verticalAlign: 'top',
      },
      pre: {
        margin: 0,
        padding: theme.spacing(2),
        overflowX: 'auto',
        background: codeBackground,
        border: `1px solid ${theme.colors.border.weak}`,
        borderRadius: theme.shape.radius.default,
        '& code': {
          background: 'none',
          border: 'none',
          padding: 0,
        },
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
