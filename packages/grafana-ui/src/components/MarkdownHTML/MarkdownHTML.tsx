import { forwardRef, type HTMLAttributes } from 'react';

import { textUtil } from '@grafana/data';

export interface MarkdownHTMLProps extends Omit<HTMLAttributes<HTMLDivElement>, 'dangerouslySetInnerHTML'> {
  html: string;
}

/**
 * Renders sanitized markdown HTML. The `html` string is sanitized with the default markdown
 * sanitization policy before being injected, so callers must not pass unsanitized content or
 * disable sanitization for user-controlled input.
 */
export const MarkdownHTML = forwardRef<HTMLDivElement, MarkdownHTMLProps>(({ html, ...rest }, ref) => {
  return (
    <div
      ref={ref}
      {...rest}
      dangerouslySetInnerHTML={{ __html: textUtil.sanitizeTextPanelContent(html) }}
    />
  );
});

MarkdownHTML.displayName = 'MarkdownHTML';
