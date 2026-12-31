import { faro } from '@grafana/faro-web-sdk';

/**
 * Returns the active Faro session ID, or undefined when Faro is not initialized.
 * Read it on demand: Faro rotates the session on inactivity or expiry.
 */
export function getFaroSessionId(): string | undefined {
  return faro.api?.getSession()?.id || undefined;
}
