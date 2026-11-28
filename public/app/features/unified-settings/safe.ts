import { type IconName, isIconName } from '@grafana/data';

const ICON_NAME = /^[a-z][a-z0-9-]*$/;

/**
 * Icon names come from plugin-written text (plugin.json `settings` and settings schemas). `isIconName` answers yes
 * for names such as `__proto__` and `constructor` because it looks the name up in a plain object, and the icon then
 * requests a file by that name.
 */
export function isSafeIconName(value: unknown): value is IconName {
  return typeof value === 'string' && ICON_NAME.test(value) && !(value in Object.prototype) && isIconName(value);
}

const MAX_URL_LENGTH = 512;
// Characters that make a path mean something other than what its prefix says: dot segments, percent-encoding
// that decodes to them, backslashes, path parameters and control characters
const UNSAFE_URL_CHARACTERS = /\.\.|%|\\|;|[\u0000-\u001f\u007f]/;

/**
 * Whether `url` is a page inside the plugin's own routes. Page placement is plugin-supplied text (plugin.json
 * `settings`), so this is what keeps a hub entry from sending an admin to another plugin's page, to an admin page,
 * or off the site.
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

const DNS_LABEL = '[a-z0-9]([a-z0-9-]*[a-z0-9])?';
const DNS_SUBDOMAIN = new RegExp(`^${DNS_LABEL}(\\.${DNS_LABEL})*$`);
const RESOURCE_NAME = new RegExp(`^${DNS_LABEL}$`);
const API_VERSION = /^v[0-9]+((alpha|beta)[0-9]+)?$/;
const MAX_SUBDOMAIN_LENGTH = 253;
const MAX_LABEL_LENGTH = 63;

const isSubdomain = (value: unknown): value is string =>
  typeof value === 'string' && value.length <= MAX_SUBDOMAIN_LENGTH && DNS_SUBDOMAIN.test(value);

/**
 * Whether a plugin-written object reference is well formed. Each part becomes a segment of an API path the form
 * reads and writes as the admin, so only Kubernetes name syntax gets through: no slashes, dot segments or
 * encodings that would turn the request into one for another path.
 */
export function isSafeResourceRef(
  value: unknown
): value is { group: string; version: string; resource: string; name: string } {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return false;
  }
  const { group, version, resource, name } = Object.fromEntries(Object.entries(value));
  return (
    isSubdomain(group) &&
    typeof version === 'string' &&
    API_VERSION.test(version) &&
    typeof resource === 'string' &&
    resource.length <= MAX_LABEL_LENGTH &&
    RESOURCE_NAME.test(resource) &&
    isSubdomain(name)
  );
}
