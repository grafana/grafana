import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';

export const getSegmentStyles = (theme: GrafanaTheme2) => {
  return {
    segment: css({
      cursor: 'pointer',
      width: 'auto',
    }),

    queryPlaceholder: css({
      color: theme.colors.text.disabled,
    }),

    disabled: css({
      cursor: 'not-allowed',
      opacity: 0.65,
      boxShadow: 'none',
    }),

    input: css({
      display: 'block',
      position: 'relative',
      width: '100%',
      height: theme.spacing(theme.components.height.md),
      margin: theme.spacing(0, 0.5, 0.5, 0),
      padding: theme.spacing(0, 1),
      fontSize: theme.typography.size.md,
      lineHeight: '18px',
      color: theme.components.input.text,
      backgroundColor: theme.components.input.background,
      backgroundClip: 'padding-box',
      border: `1px solid ${theme.components.input.borderColor}`,
      borderRadius: theme.shape.radius.default,

      '&:focus': {
        borderColor: theme.colors.primary.border,
        outline: 'none',
      },

      '&::placeholder': {
        color: theme.colors.text.disabled,
        opacity: 1,
      },

      // Dim the text while the query is hidden
      '.query-editor-row--disabled &': {
        color: theme.colors.text.secondary,
      },
    }),
  };
};
