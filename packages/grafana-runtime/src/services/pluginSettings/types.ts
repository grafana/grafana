import { type PluginMeta, type KeyValue } from '@grafana/data';

import type { Spec as v0alpha1Spec } from '../pluginMeta/types/meta/types.spec.gen';

interface UpdateInlineSecureValue {
  /**
   * Reference to an existing secure value.
   * - On GET (read): a redacted server-generated reference
   *   — never the plaintext. Treat as opaque.
   * - On PUT (write): keeps the referenced value unchanged.
   */
  name: string;
}

interface CreateInlineSecureValue {
  /** PUT-only: new plaintext for this key, replacing any existing value. */
  create: string;
  /** PUT-only: optional description stored alongside the new value. */
  description?: string;
}

interface DeleteInlineSecureValue {
  /** PUT-only: delete this secure value on the server. */
  remove: true;
}

/**
 * Inline secure value for a plugin settings PUT body. The server expects
 * exactly one of `name`, `create`, or `remove` to be set per key. TypeScript
 * cannot enforce this — callers must pick one variant.
 *
 * The shape is also what the server returns on GET; see per-field docs for
 * how each field's meaning differs between read and write.
 */
export type InlineSecureValue = UpdateInlineSecureValue | CreateInlineSecureValue | DeleteInlineSecureValue;

/** Map of secure-value keys to their inline values. */
export type InlineSecureValues = Record<string, InlineSecureValue>;

interface ObjectMeta {
  name: string;
  namespace: string;
  uid: string;
  resourceVersion: string;
}

export interface WrappedSettingsSpec<T extends KeyValue = {}> {
  enabled: boolean;
  jsonData?: T;
  pinned?: boolean;
}

export type SettingsSpec = WrappedSettingsSpec | Record<string, unknown>;

// Older apiservers always return enabled but may omit jsonData for unconfigured apps.
// A boolean enabled remains reserved for the wrapper until the migration is complete.
export function isWrappedSettingsSpec(spec: SettingsSpec): spec is WrappedSettingsSpec {
  return typeof spec.enabled === 'boolean';
}

export interface Settings {
  apiVersion: string;
  kind: 'Settings';
  metadata: ObjectMeta;
  spec: SettingsSpec;
  secure?: InlineSecureValues;
}

export type SettingsMapper = (spec: v0alpha1Spec, settings?: Settings) => PluginMeta;
