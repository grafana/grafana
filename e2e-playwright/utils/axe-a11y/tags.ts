import { DEFAULT_A11Y_TAGS } from '@grafana/plugin-e2e';

// Use DEFAULT_A11Y_TAGS directly once plugin-e2e includes WCAG 2.2 AA.
export const WCAG_AA_TAGS = [...new Set([...DEFAULT_A11Y_TAGS, 'wcag22aa'])];
