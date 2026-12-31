import { sanitizeUrl as braintreeSanitizeUrl } from '@braintree/sanitize-url';
import DOMPurify from 'dompurify';
import * as xss from 'xss';

const XSSWL = Object.keys(xss.whiteList).reduce<xss.IWhiteList>((acc, element) => {
  acc[element] = xss.whiteList[element]?.concat(['class', 'style']);
  return acc;
}, {});

// Add iframe tags to XSSWL.
// We don't allow the sandbox attribute, since it can be overridden, instead we add it below.
XSSWL.iframe = ['src', 'width', 'height'];

// Allow button elements with safe presentational attributes.
// Event handlers (onclick etc.) are stripped by the xss library automatically.
XSSWL.button = ['class', 'style', 'type', 'disabled'];

/** A tag, or an attribute on a tag, that the Text panel sanitizer removed. */
export interface FilteredMarkup {
  tag: string;
  attribute?: string;
}

/** The sanitizer sets these on every iframe, so an author's own value is replaced rather than lost. */
const IFRAME_MANAGED_ATTRS = new Set(['sandbox', 'credentialless', 'referrerpolicy']);

const CSS_FILTER = {
  whiteList: {
    ...xss.getDefaultCSSWhiteList(),
    'flex-direction': true,
    'flex-wrap': true,
    'flex-basis': true,
    'flex-grow': true,
    'flex-shrink': true,
    'flex-flow': true,
    gap: true,
    order: true,
    'justify-content': true,
    'justify-items': true,
    'justify-self': true,
    'align-items': true,
    'align-content': true,
    'align-self': true,
    overflow: true,
    'overflow-x': true,
    'overflow-y': true,
    'table-layout': true,
    'white-space': true,
  },
};

function textPanelFilter(report?: (item: FilteredMarkup) => void) {
  return new xss.FilterXSS({
    // Add sandbox attribute to iframe tags if an attribute is allowed.
    onTagAttr(tag, name, value, isWhiteAttr) {
      if (tag === 'iframe') {
        if (!isWhiteAttr && !IFRAME_MANAGED_ATTRS.has(name)) {
          report?.({ tag, attribute: name });
        }
        return isWhiteAttr
          ? ` ${name}="${xss.escapeAttrValue(sanitizeUrl(value))}" sandbox credentialless referrerpolicy=no-referrer`
          : '';
      }
      return;
    },
    onIgnoreTag(tag) {
      report?.({ tag });
      return;
    },
    onIgnoreTagAttr(tag, name) {
      report?.({ tag, attribute: name });
      return;
    },
    onTag(tag, html, options) {
      if (html === '<input disabled="" type="checkbox">' || html === '<input checked="" disabled="" type="checkbox">') {
        return html;
      }
      return;
    },
    whiteList: XSSWL,
    css: CSS_FILTER,
  });
}

const sanitizeTextPanelWhitelist = textPanelFilter();

/**
 * Return a sanitized string that is going to be rendered in the browser to prevent XSS attacks.
 * Note that sanitized tags will be removed, such as "<script>".
 * We don't allow form or input elements.
 */
export function sanitize(unsanitizedString: string): string {
  try {
    DOMPurify.addHook('afterSanitizeAttributes', (node) => {
      if (node.tagName === 'A' && node.getAttribute('target') === '_blank') {
        node.setAttribute('rel', 'noopener noreferrer');
      }
    });

    return DOMPurify.sanitize(unsanitizedString, {
      USE_PROFILES: { html: true },
      FORBID_TAGS: ['form', 'input'],
      ADD_ATTR: ['target'],
    });
  } catch (error) {
    console.error('String could not be sanitized', unsanitizedString);
    return escapeHtml(unsanitizedString);
  } finally {
    DOMPurify.removeHook('afterSanitizeAttributes');
  }
}

function sanitizeTrustedTypesRSS(unsanitizedString: string): TrustedHTML {
  return DOMPurify.sanitize(unsanitizedString, {
    RETURN_TRUSTED_TYPE: true,
    ADD_ATTR: ['xmlns:atom', 'version', 'property', 'content'],
    ADD_TAGS: ['rss', 'meta', 'channel', 'title', 'link', 'description', 'atom:link', 'item', 'pubDate', 'guid'],
    PARSER_MEDIA_TYPE: 'application/xhtml+xml',
  });
}

function sanitizeTrustedTypes(unsanitizedString: string): TrustedHTML {
  return DOMPurify.sanitize(unsanitizedString, { RETURN_TRUSTED_TYPE: true });
}

/**
 * Returns string safe from XSS attacks to be used in the Text panel plugin.
 *
 * Even though we allow the style-attribute, there's still default filtering applied to it
 * Info: https://github.com/leizongmin/js-xss#customize-css-filter
 * Whitelist: https://github.com/leizongmin/js-css-filter/blob/master/lib/default.js
 */
export function sanitizeTextPanelContent(unsanitizedString: string): string {
  try {
    return sanitizeTextPanelWhitelist.process(unsanitizedString);
  } catch (error) {
    console.error('String could not be sanitized', unsanitizedString);
    return 'Text string could not be sanitized';
  }
}

/**
 * Same output as sanitizeTextPanelContent, plus each distinct tag or attribute it removed,
 * so an editor can tell the author why part of their markup does nothing.
 */
export function sanitizeTextPanelContentWithReport(unsanitizedString: string): {
  html: string;
  filtered: FilteredMarkup[];
} {
  const seen = new Map<string, FilteredMarkup>();
  const filter = textPanelFilter((item) => {
    const tag = item.tag.toLowerCase();
    const attribute = item.attribute?.toLowerCase();
    seen.set(`${tag} ${attribute ?? ''}`, attribute ? { tag, attribute } : { tag });
  });
  try {
    return { html: filter.process(unsanitizedString), filtered: [...seen.values()] };
  } catch (error) {
    console.error('String could not be sanitized', unsanitizedString);
    return { html: 'Text string could not be sanitized', filtered: [] };
  }
}

// Returns sanitized SVG, free from XSS attacks to be used when rendering SVG content.
function sanitizeSVGContent(unsanitizedString: string): string {
  return DOMPurify.sanitize(unsanitizedString, { USE_PROFILES: { svg: true, svgFilters: true } });
}

// Attributes on the outermost <svg> that let it paint outside its own layout box,
// e.g. style="position:fixed;inset:0;z-index:9999" or transform="scale(100)" to cover the page.
const UNTRUSTED_SVG_ROOT_FORBID_ATTR = ['style', 'transform', 'overflow'];

// Like sanitizeSVGContent, but for SVGs that do not ship with Grafana
// Inlined SVG <style> applies to the whole document, and <image>/<feImage> pull in content this sanitizer
// never inspects, so they are removed.
function sanitizeUntrustedSVGContent(unsanitizedString: string): string {
  const fragment = DOMPurify.sanitize(unsanitizedString, {
    USE_PROFILES: { svg: true, svgFilters: true },
    FORBID_TAGS: ['style', 'image', 'feImage'],
    RETURN_DOM_FRAGMENT: true,
  });
  if (!fragment) {
    return '';
  }

  const container = document.createElement('div');
  container.appendChild(fragment);
  for (const root of container.querySelectorAll(':scope > svg')) {
    UNTRUSTED_SVG_ROOT_FORBID_ATTR.forEach((attr) => root.removeAttribute(attr));
  }

  return container.innerHTML;
}

// Return a sanitized URL, free from XSS attacks, such as javascript:alert(1)
export function sanitizeUrl(url: string): string {
  return braintreeSanitizeUrl(url);
}

// Returns true if the string contains ANSI color codes.
function hasAnsiCodes(input: string): boolean {
  return /\u001b\[\d{1,2}m/.test(input);
}

// Returns a string with HTML entities escaped.
function escapeHtml(str: string): string {
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/'/g, '&#39;')
    .replace(/"/g, '&quot;');
}

export class PathValidationError extends Error {
  constructor(message = 'Invalid request path') {
    super(message);
    this.name = 'PathValidationError';
    // Maintains proper stack trace for where error was thrown (only available on V8)
    if (Error.captureStackTrace) {
      Error.captureStackTrace(this, PathValidationError);
    }
  }
}

/**
 * Validates a path or URL, protecting against path traversal attacks.
 * Returns the original input if safe, or throw an error
 */
export function validatePath<OriginalPath extends string>(path: OriginalPath): OriginalPath {
  try {
    let decoded: string = path;
    while (true) {
      const nextDecode = decodeURIComponent(decoded);
      if (nextDecode === decoded) {
        break; // String is fully decoded.
      }
      decoded = nextDecode;
    }

    // Validate the entire decoded string for traversal attempts
    // This prevents attacks that use query separators to hide traversal payloads
    if (/\.\.|\/\\|[\t\n\r]/.test(decoded)) {
      throw new PathValidationError();
    }

    // Return the original path (not the decoded version) to preserve the full URL
    return path;
  } catch (err) {
    // Rethrow the original PathValidationError to preserve the stack trace
    if (err instanceof PathValidationError) {
      throw err;
    }

    // A decoding error can happen with malformed URIs (e.g., % not followed by hex).
    // These are suspicious, so we treat them as traversal attempts.
    throw new PathValidationError('Error validating request path');
  }
}

export const textUtil = {
  escapeHtml,
  hasAnsiCodes,
  sanitize,
  sanitizeTextPanelContent,
  sanitizeTextPanelContentWithReport,
  sanitizeUrl,
  sanitizeSVGContent,
  sanitizeUntrustedSVGContent,
  sanitizeTrustedTypes,
  sanitizeTrustedTypesRSS,
};
