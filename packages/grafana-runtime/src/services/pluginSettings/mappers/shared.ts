import { type SettingsSpec, type WrappedSettingsSpec } from '../types';

export function isWrappedSettingsSpec(spec: SettingsSpec): spec is WrappedSettingsSpec {
  // The existing backend omits empty jsonData. Prefer its wrapped format for an enabled-only spec.
  return (
    typeof spec.enabled === 'boolean' &&
    (Object.hasOwn(spec, 'jsonData') || Object.keys(spec).every((key) => key === 'enabled'))
  );
}
