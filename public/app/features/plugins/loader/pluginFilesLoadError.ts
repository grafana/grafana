const PLUGIN_FILE_FETCH_ERROR = 'PluginFileFetchError';

// SystemJS errors 3, 4 and 7: script load error, not JavaScript, HTTP error status.
const SYSTEMJS_FILE_ERROR = /\(SystemJS Error#(3|4|7) /;

// fetch() rejects with a TypeError, which plugin code can also throw, so mark it.
export function createPluginFileFetchError(url: string, cause: unknown): Error {
  const error = new Error(`Failed to fetch ${url}`, { cause });
  error.name = PLUGIN_FILE_FETCH_ERROR;
  return error;
}

/** Returns details when module.js or a chunk did not load, and undefined for errors from plugin code. */
export function getPluginFilesLoadErrorDetails(error: unknown): string | undefined {
  let current = error;
  // Loaders wrap the original error in `cause`.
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
