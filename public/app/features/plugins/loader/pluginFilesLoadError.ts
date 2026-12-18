const PLUGIN_FILE_FETCH_ERROR = 'PluginFileFetchError';

// SystemJS errors for a file that it could not load: 3 = the script tag failed to load,
// 4 = the response is not JavaScript, 7 = the response has an HTTP error status.
const SYSTEMJS_FILE_ERROR = /\(SystemJS Error#(3|4|7) /;

/**
 * fetch() rejects only for a network error or a failed integrity check. It rejects with a
 * TypeError, as plugin code can, so mark it to tell the two apart.
 */
export function createPluginFileFetchError(url: string, cause: unknown): Error {
  const error = new Error(`Failed to fetch ${url}`, { cause });
  error.name = PLUGIN_FILE_FETCH_ERROR;
  return error;
}

/**
 * Returns details about the failed request when the browser could not load the plugin files:
 * module.js or a webpack chunk. Errors that the plugin code throws give undefined.
 */
export function getPluginFilesLoadErrorDetails(error: unknown): string | undefined {
  let current = error;
  // Plugin loaders wrap the original error, so look at the cause chain too.
  for (let depth = 0; typeof current === 'object' && current !== null && depth < 5; depth++) {
    const name = 'name' in current ? current.name : undefined;
    const message = 'message' in current && typeof current.message === 'string' ? current.message : '';
    if (name === 'ChunkLoadError' || name === PLUGIN_FILE_FETCH_ERROR || SYSTEMJS_FILE_ERROR.test(message)) {
      // Webpack puts the chunk URL in `request`.
      const request = 'request' in current && typeof current.request === 'string' ? current.request : '';
      return request && !message.includes(request) ? `${message}\n${request}` : message;
    }
    current = 'cause' in current ? current.cause : undefined;
  }
  return undefined;
}

export function isPluginFilesLoadError(error: unknown): boolean {
  return getPluginFilesLoadErrorDetails(error) !== undefined;
}
