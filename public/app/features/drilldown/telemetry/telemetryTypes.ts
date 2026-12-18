export type TelemetrySignal = 'log' | 'trace' | 'profile' | 'metric';

export const TELEMETRY_SIGNALS: readonly TelemetrySignal[] = ['log', 'trace', 'profile', 'metric'];

export interface ConfigMatcher {
  /** An entity property name, or one of the derived keys such as `asserts_env`. */
  property: string;
  /** Kept as the server sends it. Matching treats an operator it does not know as a failed match. */
  op: string;
  values?: string[];
}

/**
 * A Telemetry Mapping config in one shape for all four signals. The server names the mapping field per
 * signal (`entityPropertyToLogLabelMapping`, `entityPropertyToTraceLabelMapping`, and so on), and the
 * client folds them into `labelMapping`.
 */
export interface TelemetryConfig {
  name: string;
  match: ConfigMatcher[];
  defaultConfig: boolean;
  dataSourceUid: string;
  /** Lowest number wins. */
  priority: number;
  /** Entity property name to the label the signal's datasource uses for it. */
  labelMapping: Record<string, string>;
  /** Log configs only: entity property name to a structured metadata field name. */
  fieldMapping: Record<string, string>;
}

export type SignalConfigs =
  | { status: 'ok'; configs: TelemetryConfig[] }
  | { status: 'error'; message: string; httpStatus?: number };

export type AllSignalConfigs = Record<TelemetrySignal, SignalConfigs>;
