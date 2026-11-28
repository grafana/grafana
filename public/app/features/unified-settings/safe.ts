import { type IconName, isIconName } from '@grafana/data';

const ICON_NAME = /^[a-z][a-z0-9-]*$/;

/**
 * Icon names come from plugin-written schemas. `isIconName` answers yes for names such as `__proto__` and
 * `constructor` because it looks the name up in a plain object, and the icon then requests a file by that name.
 */
export function isSafeIconName(value: unknown): value is IconName {
  return typeof value === 'string' && ICON_NAME.test(value) && !(value in Object.prototype) && isIconName(value);
}

const MAX_URL_LENGTH = 512;
// Characters that make a path mean something other than what its prefix says: dot segments, percent-encoding
// that decodes to them, backslashes, path parameters and control characters
const UNSAFE_URL_CHARACTERS = /\.\.|%|\\|;|[\u0000-\u001f\u007f]/;

/**
 * Whether `url` is a page inside the plugin's own routes. The schema is plugin-supplied text, so this is what
 * keeps a hub entry from sending an admin to another plugin's page, to an admin page, or off the site.
 */
export function isOwnPluginUrl(pluginId: string, url: string): boolean {
  if (url.length > MAX_URL_LENGTH || UNSAFE_URL_CHARACTERS.test(url)) {
    return false;
  }
  return [`/a/${pluginId}`, `/plugins/${pluginId}`].some(
    (root) => url === root || ['/', '?', '#'].some((next) => url.startsWith(`${root}${next}`))
  );
}

const MAX_TITLE_LENGTH = 200;
const MAX_DESCRIPTION_LENGTH = 2000;

export const truncateTitle = (text: string) => text.slice(0, MAX_TITLE_LENGTH);
export const truncateDescription = (text: string) => text.slice(0, MAX_DESCRIPTION_LENGTH);
