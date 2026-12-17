import { type UrlQueryValue } from '@grafana/data';

export function isKioskMode(kiosk: UrlQueryValue): boolean {
  // A bare ?kiosk parses as true, but URL encoders can turn it into ?kiosk=.
  return kiosk === true || kiosk === '1' || kiosk === '';
}
