import { contextSrv } from 'app/core/services/context_srv';

import { type SettingsField } from '../schema';

/** Values that identify a stack or are pushed to it are not part of a copy. */
export function isTransferable(field: SettingsField): boolean {
  return !field.secret && !field.readOnly && field.kind !== 'status' && field.managed !== 'cloud';
}

/** What an import may write: transferable, and not behind a permission the importing user lacks. */
export function isImportable(field: SettingsField): boolean {
  return isTransferable(field) && (!field.requires || contextSrv.hasPermission(field.requires));
}
