import { act, renderHook, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import React from 'react';
import { getWrapper } from 'test/test-utils';

import { API_GROUP } from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';

import { setupMswServer } from '../mockApi';
import { createAlertRuleHandlerV1Beta1, mockK8sAlertRule } from '../mocks/server/handlers/k8s/alertRules.k8s';
import { mockK8sRecordingRule } from '../mocks/server/handlers/k8s/recordingrules.k8s';

import { useValidateRuleDryRun } from './useValidateRuleDryRun';

const server = setupMswServer();
const V1BETA1 = 'v1beta1';
const FOLDER = 'folder-uid';
const rule = mockK8sAlertRule({ uid: 'rule-1', title: 'rule-1' });

function renderHookWithKind(kind: 'AlertRule' | 'RecordingRule') {
  return renderHook(() => useValidateRuleDryRun(kind), {
    wrapper: getWrapper({ renderWithRouter: false }),
  });
}

describe('useValidateRuleDryRun', () => {
  it('starts in idle state', () => {
    const { result } = renderHookWithKind('AlertRule');
    expect(result.current.state).toEqual({ kind: 'idle' });
  });

  it('transitions idle → loading → success on a 201 response', async () => {
    server.use(createAlertRuleHandlerV1Beta1(() => ({ status: 201, body: rule })));

    const { result } = renderHookWithKind('AlertRule');
    act(() => {
      void result.current.validate(rule, FOLDER);
    });
    expect(result.current.state).toEqual({ kind: 'loading' });

    await waitFor(() => expect(result.current.state).toEqual({ kind: 'success' }));
  });

  it.each([
    [400, 'spec.title must not be empty'],
    [403, 'folder not found'],
    [409, 'a rule with this UID already exists'],
    [500, 'internal server error'],
  ])('maps a %d response to an error state carrying the server message', async (status, message) => {
    server.use(createAlertRuleHandlerV1Beta1(() => ({ status, body: { message } })));

    const { result } = renderHookWithKind('AlertRule');
    await act(async () => {
      await result.current.validate(rule, FOLDER);
    });

    expect(result.current.state).toEqual({ kind: 'error', httpStatus: status, message });
  });

  it('calls the recording-rule mutation when kind is RecordingRule', async () => {
    const recordingRule = mockK8sRecordingRule({ uid: 'rec-1', title: 'cpu:usage:rate5m' });
    let posted = false;
    let postedBody: unknown;
    server.use(
      http.post(`/apis/${API_GROUP}/${V1BETA1}/namespaces/:namespace/recordingrules`, async ({ request }) => {
        posted = true;
        postedBody = await request.json();
        return HttpResponse.json({}, { status: 201 });
      })
    );

    const { result } = renderHookWithKind('RecordingRule');
    await act(async () => {
      await result.current.validate(recordingRule, FOLDER);
    });

    expect(posted).toBe(true);
    expect((postedBody as { kind?: string }).kind).toBe('RecordingRule');
    expect(result.current.state).toEqual({ kind: 'success' });
  });

  it('reset() returns state to idle', async () => {
    server.use(createAlertRuleHandlerV1Beta1(() => ({ status: 201, body: rule })));
    const { result } = renderHookWithKind('AlertRule');
    await act(async () => {
      await result.current.validate(rule, FOLDER);
    });
    expect(result.current.state).toEqual({ kind: 'success' });
    act(() => result.current.reset());
    expect(result.current.state).toEqual({ kind: 'idle' });
  });
});
