/** Maximum wall-clock time to spend in Waiting before transitioning to Timeout. */
export const ST_POD_TIMEOUT_MS = 5 * 60 * 1000;

/** Default delay between /_/status probes while Waiting. Overridden per-poll by the Retry-After header. */
export const DEFAULT_ST_POD_POLL_INTERVAL_MS = 10 * 1000;

/** How long a Ready status is trusted before the next read triggers re-verification. */
export const ST_POD_READY_TTL_MS = 60 * 60 * 1000;

/** HTTP status the hosted gateway returns while the ST pod is still starting. */
export const ST_POD_BUSY_STATUS = 503;

/**
 * Values of the JSON `code` field the hosted gateway returns with ST_POD_BUSY_STATUS while the ST pod is
 * starting (Loading, including the captcha/checkbox case) or being restored (Restoring).
 * The MT fallback loading UI already communicates these, so no error toast is shown for them.
 */
export const ST_POD_LOADING_CODES: readonly string[] = ['Loading', 'Restoring'];
