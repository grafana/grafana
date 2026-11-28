/**
 * Props Grafana passes to a plugin component that renders one field of a schema-declared settings form. The plugin
 * exposes the component (`exposeComponent`) and the settings schema names it on the field with
 * `"x-grafana-escape": {"component": "<pluginId>/<exposedComponentId>"}`.
 *
 * @alpha
 */
export interface SettingsFieldComponentProps<T = unknown> {
  /** The field's current value, undefined while it is not set */
  value: T | undefined;
  /** Sets the field's value; undefined leaves it out of the stored settings */
  onChange: (value: T | undefined) => void;
  /** The field is locked (managed elsewhere, read only) or the user may not change it. Grafana also disables the wrapper. */
  disabled: boolean;
  /** Current settings (`jsonData`) including unsaved edits. Secrets are never included. Frozen: do not mutate. */
  values: Readonly<Record<string, unknown>>;
  /** The field's JSON schema node, `x-grafana-*` annotations included */
  schema: Readonly<Record<string, unknown>>;
  /** The message shown for this field: a client or server validation error, or the one passed to `onValidate` */
  error?: string;
  /**
   * Reports the component's own validity. A message blocks Save and is shown on the field; undefined clears it.
   * Grafana clears it when the component unmounts, for example when a condition hides the field.
   */
  onValidate: (message: string | undefined) => void;
  /** Id to put on the main input, so Grafana's label points at it */
  id: string;
  /** Ids of the field's description, hints and error, for the main input's `aria-describedby` */
  describedBy?: string;
}
