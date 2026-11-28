import { type SettingsAction, type SettingsField } from '../model';
import { type Values } from '../paths';
import { type FieldManagement } from '../provenance';
import { type SecureFieldState, type SecureState, type SettingsErrors } from '../validation';

import { type ActionResult } from './actions';

/** Why a field cannot be edited */
export type FieldLock = 'managed' | 'permission' | 'readonly';

/** Everything the form needs from the page. The form itself is controlled: it owns no state. */
export interface FieldRenderContext {
  values: Values;
  errors: SettingsErrors;
  /** Messages plugin components reported for their fields (`onValidate`); they block Save like `errors` */
  componentErrors: SettingsErrors;
  secure: SecureState;
  dirty: boolean;
  /** Stable between renders: rows are memoised on them */
  setValue: (field: SettingsField, value: unknown) => void;
  setSecure: (field: SettingsField, patch: Partial<SecureFieldState>) => void;
  setComponentError: (field: SettingsField, message: string | undefined) => void;
  lockOf: (field: SettingsField) => FieldLock | undefined;
  /** Fields the settings object's manager set; stable per field */
  management: Record<string, FieldManagement>;
  actionResults: Record<string, ActionResult>;
  /** Latest result of an action with `resultTo: 'status'`; shown by status fields */
  statusResult?: ActionResult;
  hasStatusField: boolean;
  runAction: (action: SettingsAction) => void;
  /** The plugin whose resources serve actions and `x-grafana-options-from`; undefined in forms without one */
  resourcesPluginId?: string;
  highlightKey?: string;
  /** Every editable field needs a reload: say so once at the top instead of under each field */
  sharedReloadHint: boolean;
}
