import { isFetchError } from '@grafana/runtime';
import { getStatusFromError } from 'app/core/utils/errors';

/** Why a page could not be captured, for example that the dashboard does not exist. */
export interface RenderFailure {
  /** HTTP status of the failed request, when there is one. */
  status?: number;
  message: string;
}

const MAX_FAILURE_MESSAGE_LENGTH = 200;

/**
 * Builds the reason to send to the renderer from a load error. It reads only the text the error
 * carries on purpose, so a fetch error without any is described by its status and never serialized,
 * which would put the request URL, headers and response body on the channel.
 */
export function renderFailureFromError(err: unknown): RenderFailure {
  const status = getStatusFromError(err);
  const text = readableText(err);
  const message = text.trim() || (status ? `The request failed with status ${status}` : 'The page failed to load');
  return { status, message: message.slice(0, MAX_FAILURE_MESSAGE_LENGTH) };
}

function readableText(err: unknown): string {
  if (typeof err === 'string') {
    return err;
  }
  if (err instanceof Error) {
    return err.message;
  }
  if (isFetchError(err)) {
    return typeof err.data?.message === 'string' ? err.data.message : (err.statusText ?? '');
  }
  if (typeof err === 'object' && err !== null && 'message' in err && typeof err.message === 'string') {
    return err.message;
  }
  return '';
}

/**
 * Tells grafana-image-renderer that a capture has ended, over the chromedp binding it injects.
 * A no-op when the page is not being captured, because the binding is only present then.
 *
 * The renderer stops waiting as soon as any message arrives, so sending this early produces an
 * incomplete capture.
 *
 * Pass `error` with `success: false` when the page could not load and there is nothing worth capturing.
 * The renderer then fails the request with that reason instead of returning an image of the error page.
 * `success: false` without an error is still captured, which is what a partial capture relies on.
 */
export function sendRenderComplete(success: boolean, error?: RenderFailure): void {
  window.__grafanaImageRendererMessageChannel?.(
    JSON.stringify({ type: 'REPORT_RENDER_COMPLETE', data: error ? { success, error } : { success } })
  );
}
