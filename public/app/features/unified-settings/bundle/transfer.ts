import { contextSrv } from 'app/core/services/context_srv';

import { type SettingsField } from '../schema';

/**
 * Values a copy can carry. What a stack's manager pushes is decided per object from its provenance (managed-keys),
 * not here: the schema alone cannot tell whether anything manages the value on a given stack.
 */
export function isTransferable(field: SettingsField): boolean {
  return !field.secret && !field.readOnly && field.kind !== 'status';
}

/** What an import may write: transferable, and not behind a permission the importing user lacks. */
export function isImportable(field: SettingsField): boolean {
  return isTransferable(field) && (!field.requires || contextSrv.hasPermission(field.requires));
}

/** A secret an import may ask for: one the form lets this user edit, so not read only or behind a permission */
export function canEnterSecret(field: SettingsField): boolean {
  return !field.readOnly && (!field.requires || contextSrv.hasPermission(field.requires));
}
