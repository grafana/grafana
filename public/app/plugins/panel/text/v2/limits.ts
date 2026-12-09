/** Hard ceiling on the rows a single render pass may cover, so a large query cannot hang the panel. */
export const MAX_RENDERED_ROWS = 1000;

/** Render cost follows output size, not row count, and markdown-it degrades superlinearly. */
export const MAX_RENDERED_CHARS = 100_000;

// Keep one extra character so the renderer can recognize and report truncated output.
export const MAX_GUEST_OUTPUT_CHARS = MAX_RENDERED_CHARS + 1;
export const MAX_SOURCE_CHARS = 100_000;
export const MAX_CSS_CHARS = 100_000;
