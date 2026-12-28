import { type UrlQueryValue } from '@grafana/data';

/** True for absolute `http:` / `https:` URLs; relative paths and other schemes are false. */
export function isHttpUrl(value: string): boolean {
  try {
    const { protocol } = new URL(value);
    return protocol === 'http:' || protocol === 'https:';
  } catch {
    return false;
  }
}

export function isKioskMode(kiosk: UrlQueryValue): boolean {
  // A bare ?kiosk parses as true, but URL encoders can turn it into ?kiosk=.
  return kiosk === true || kiosk === '1' || kiosk === '';
}
