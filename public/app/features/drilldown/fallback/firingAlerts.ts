import { getBackendSrv, isFetchError } from '@grafana/runtime';

/** The Grafana-managed Alertmanager, which the alerting API addresses as `grafana`. */
export const GRAFANA_ALERTMANAGER = 'grafana';
/** How many alerts the page shows. */
export const ALERTS_SHOWN = 3;

export interface FiringAlert {
  fingerprint: string;
  alertname: string;
  severity?: string;
  summary?: string;
  /** The service the alert is about, from its `service_name` label, else its `service` label. */
  service: string;
  namespace?: string;
  cluster?: string;
  startsAt: string;
}

export type FiringAlerts =
  // The alerts that name a service, each once. Not ranked.
  { status: 'ok'; alerts: FiringAlert[] } | { status: 'error'; message: string; httpStatus?: number };

type Raw = Record<string, unknown>;

const isRecord = (value: unknown): value is Raw => typeof value === 'object' && value !== null && !Array.isArray(value);

const text = (value: unknown): string | undefined =>
  typeof value === 'string' && value.trim() !== '' ? value.trim() : undefined;

// The alerts that name a service. A `job` is the scrape job of the metric that raised the alert, such as
// kube-state-metrics, so it says nothing about which service is affected, and neither does a `container`. Only an alert
// that carries a service label is about a service.
const SERVICE_MATCHERS = ['service_name=~".+"', 'service=~".+"'];

function parseAlert(raw: unknown): FiringAlert | undefined {
  if (!isRecord(raw) || !isRecord(raw.labels)) {
    return undefined;
  }
  const state = isRecord(raw.status) ? raw.status.state : undefined;
  const { labels } = raw;
  const service = text(labels.service_name) ?? text(labels.service);
  const alertname = text(labels.alertname);
  const fingerprint = text(raw.fingerprint);
  const startsAt = text(raw.startsAt);
  // An alert that is not active has not started firing, so it is left out.
  if (state !== 'active' || service === undefined || alertname === undefined || fingerprint === undefined) {
    return undefined;
  }
  return {
    fingerprint,
    alertname,
    severity: text(labels.severity),
    summary: isRecord(raw.annotations) ? text(raw.annotations.summary) : undefined,
    service,
    namespace: text(labels.namespace),
    cluster: text(labels.cluster),
    startsAt: startsAt ?? '',
  };
}

/**
 * The firing alerts of an Alertmanager that name a service. The Alertmanager is asked for the alerts with each service
 * label, because its whole list can hold thousands of alerts that name no service. An alert with both labels is
 * counted once. A failed request is returned as a result, and an aborted one rethrows.
 */
export async function fetchFiringAlerts(alertmanagerUid: string, abortSignal?: AbortSignal): Promise<FiringAlerts> {
  try {
    const answers = await Promise.all(
      SERVICE_MATCHERS.map((filter): Promise<unknown> =>
        getBackendSrv().get(
          `/api/alertmanager/${encodeURIComponent(alertmanagerUid)}/api/v2/alerts`,
          { active: true, silenced: false, inhibited: false, filter },
          undefined,
          { showErrorAlert: false, abortSignal }
        )
      )
    );
    const byFingerprint = new Map<string, FiringAlert>();
    for (const answer of answers) {
      for (const raw of Array.isArray(answer) ? answer : []) {
        const alert = parseAlert(raw);
        if (alert) {
          byFingerprint.set(alert.fingerprint, alert);
        }
      }
    }
    return { status: 'ok', alerts: [...byFingerprint.values()] };
  } catch (error) {
    if (abortSignal?.aborted) {
      throw error;
    }
    if (isFetchError(error)) {
      const detail = isRecord(error.data) ? (error.data.message ?? error.data.error) : undefined;
      return {
        status: 'error',
        httpStatus: error.status,
        message: typeof detail === 'string' ? detail : (error.statusText ?? `HTTP ${error.status}`),
      };
    }
    return { status: 'error', message: error instanceof Error ? error.message : String(error) };
  }
}

const SEVERITY_ORDER: Record<string, number> = { critical: 0, warning: 1, info: 2 };
// A severity this page does not know, or none, ranks after the three it does.
const UNKNOWN_SEVERITY = 3;

// Alertmanager writes a start time as RFC 3339 in UTC, which sorts as text in time order.
const byText = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

/** The most urgent alerts: by severity, critical first, then the one that started firing last. */
export function topAlerts(alerts: readonly FiringAlert[], limit = ALERTS_SHOWN): FiringAlert[] {
  const rank = (alert: FiringAlert) => SEVERITY_ORDER[alert.severity ?? ''] ?? UNKNOWN_SEVERITY;
  return [...alerts]
    .sort((a, b) => rank(a) - rank(b) || byText(b.startsAt, a.startsAt) || byText(a.fingerprint, b.fingerprint))
    .slice(0, limit);
}
