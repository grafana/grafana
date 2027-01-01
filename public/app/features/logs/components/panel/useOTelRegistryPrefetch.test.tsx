import { OpenFeatureProvider } from '@openfeature/react-sdk';
import { renderHook } from '@testing-library/react';
import { type ReactNode } from 'react';

import { FieldType, toDataFrame } from '@grafana/data';
import { FlagKeys } from '@grafana/runtime/internal';
import { getTestFeatureFlagClient, setTestFlags } from '@grafana/test-utils/unstable';

import { OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME } from '../fieldSelector/logFields';
import { createLogLine } from '../mocks/logRow';
import { prefetchRegistryNamespaces } from '../otel/registry';

import { useOTelRegistryPrefetch } from './useOTelRegistryPrefetch';

jest.mock('../otel/registry', () => ({
  prefetchRegistryNamespaces: jest.fn(),
}));

const prefetchMock = jest.mocked(prefetchRegistryNamespaces);

const wrapper = ({ children }: { children: ReactNode }) => (
  <OpenFeatureProvider client={getTestFeatureFlagClient()}>{children}</OpenFeatureProvider>
);

function createOTelLog(labels: Record<string, string>, extraFields: string[] = []) {
  return createLogLine({
    labels: { severity_number: '9', ...labels },
    dataFrame: toDataFrame({
      refId: 'A',
      fields: [
        { name: 'Time', type: FieldType.time, values: [1] },
        { name: 'Line', type: FieldType.string, values: ['log message 1'] },
        ...extraFields.map((name) => ({ name, type: FieldType.string, values: ['value'] })),
      ],
    }),
  });
}

describe('useOTelRegistryPrefetch', () => {
  beforeEach(() => {
    prefetchMock.mockClear();
    setTestFlags({ [FlagKeys.GrafanaOtelLogDetails]: true });
  });

  afterAll(() => {
    setTestFlags({});
  });

  it('prefetches the label and field names of all OTel logs together', () => {
    const logs = [
      createOTelLog({ k8s_pod_name: 'pod-1' }, ['trace_id']),
      createOTelLog({ k8s_pod_name: 'pod-2', http_method: 'GET' }, ['trace_id']),
    ];

    renderHook(() => useOTelRegistryPrefetch(logs, true), { wrapper });

    expect(prefetchMock).toHaveBeenCalledTimes(1);
    expect([...prefetchMock.mock.calls[0][0]].sort()).toEqual([
      'Line',
      'Time',
      'http_method',
      'k8s_pod_name',
      'severity_number',
      'trace_id',
    ]);
  });

  it('ignores logs that are not OTel logs', () => {
    const otelLog = createOTelLog({ k8s_pod_name: 'pod-1' });
    const plainLog = createLogLine({ labels: { app: 'grafana' } });

    renderHook(() => useOTelRegistryPrefetch([otelLog, plainLog], true), { wrapper });

    expect(prefetchMock).toHaveBeenCalledTimes(1);
    expect([...prefetchMock.mock.calls[0][0]]).not.toContain('app');
  });

  it('does not prefetch the synthetic log line attributes field', () => {
    const log = createOTelLog({ k8s_pod_name: 'pod-1', [OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME]: 'k8s_pod_name=pod-1' });

    renderHook(() => useOTelRegistryPrefetch([log], true), { wrapper });

    expect([...prefetchMock.mock.calls[0][0]]).toContain('k8s_pod_name');
    expect([...prefetchMock.mock.calls[0][0]]).not.toContain(OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME);
  });

  it('prefetches nothing when no log is an OTel log', () => {
    renderHook(() => useOTelRegistryPrefetch([createLogLine({ labels: { app: 'grafana' } })], true), { wrapper });

    expect(prefetchMock).not.toHaveBeenCalled();
  });

  it('prefetches nothing when OTel log details are disabled', () => {
    setTestFlags({ [FlagKeys.GrafanaOtelLogDetails]: false });

    renderHook(() => useOTelRegistryPrefetch([createOTelLog({ k8s_pod_name: 'pod-1' })], true), { wrapper });

    expect(prefetchMock).not.toHaveBeenCalled();
  });

  it('prefetches nothing when the log list has log details disabled', () => {
    renderHook(() => useOTelRegistryPrefetch([createOTelLog({ k8s_pod_name: 'pod-1' })], false), { wrapper });

    expect(prefetchMock).not.toHaveBeenCalled();
  });

  it('prefetches once log details become enabled', () => {
    const logs = [createOTelLog({ k8s_pod_name: 'pod-1' })];

    const { rerender } = renderHook(({ enabled }) => useOTelRegistryPrefetch(logs, enabled), {
      initialProps: { enabled: false },
      wrapper,
    });
    expect(prefetchMock).not.toHaveBeenCalled();

    rerender({ enabled: true });

    expect(prefetchMock).toHaveBeenCalledTimes(1);
    expect([...prefetchMock.mock.calls[0][0]]).toContain('k8s_pod_name');
  });

  it('prefetches again when new logs are listed', () => {
    const first = [createOTelLog({ k8s_pod_name: 'pod-1' })];
    const second = [createOTelLog({ db_system: 'postgres' })];

    const { rerender } = renderHook(({ logs }) => useOTelRegistryPrefetch(logs, true), {
      initialProps: { logs: first },
      wrapper,
    });
    rerender({ logs: second });

    expect(prefetchMock).toHaveBeenCalledTimes(2);
    expect([...prefetchMock.mock.calls[1][0]]).toContain('db_system');
  });
});
