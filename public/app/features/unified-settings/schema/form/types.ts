import { type SettingsAction, type SettingsField } from '../model';
import { type Values } from '../paths';
import { type SecureFieldState, type SecureState, type SettingsErrors } from '../validation';

import { type ActionResult } from './actions';

/** Why a field cannot be edited */
export type FieldLock = 'cloud' | 'permission' | 'readonly';

/** Everything the field rows need from the page. The form itself is controlled: it owns no state. */
export interface FieldRenderContext {
  values: Values;
  errors: SettingsErrors;
  secure: SecureState;
  dirty: boolean;
  setValue: (field: SettingsField, value: unknown) => void;
  setSecure: (field: SettingsField, patch: Partial<SecureFieldState>) => void;
  lockOf: (field: SettingsField) => FieldLock | undefined;
  actionResults: Record<string, ActionResult>;
  /** Latest result of an action with `resultTo: 'status'`; shown by status fields */
  statusResult?: ActionResult;
  hasStatusField: boolean;
  runAction: (action: SettingsAction) => void;
  highlightKey?: string;
}
