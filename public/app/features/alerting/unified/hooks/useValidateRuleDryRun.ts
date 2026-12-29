import { useCallback, useState } from 'react';

import {
  type AlertRule,
  type RecordingRule,
  useCreateAlertRuleMutation,
  useCreateRecordingRuleMutation,
} from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';

import { stringifyErrorLike } from '../utils/misc';

export type RuleManifestKind = 'AlertRule' | 'RecordingRule';
export type RuleManifestResource = AlertRule | RecordingRule;

export type ValidateRuleDryRunState =
  | { kind: 'idle' }
  | { kind: 'loading' }
  | { kind: 'success' }
  | { kind: 'error'; httpStatus: number; message: string };

export interface UseValidateRuleDryRun {
  state: ValidateRuleDryRunState;
  validate: (resource: RuleManifestResource, folderUid: string) => Promise<void>;
  reset: () => void;
}

function isAlertRule(resource: RuleManifestResource, ruleKind: RuleManifestKind): resource is AlertRule {
  return ruleKind === 'AlertRule';
}

export function useValidateRuleDryRun(ruleKind: RuleManifestKind): UseValidateRuleDryRun {
  const [state, setState] = useState<ValidateRuleDryRunState>({ kind: 'idle' });
  const [createAlertRule] = useCreateAlertRuleMutation();
  const [createRecordingRule] = useCreateRecordingRuleMutation();

  const validate = useCallback(
    async (resource: RuleManifestResource, _folderUid: string) => {
      setState({ kind: 'loading' });
      try {
        if (isAlertRule(resource, ruleKind)) {
          await createAlertRule({
            dryRun: 'All',
            alertRule: resource,
          }).unwrap();
        } else {
          await createRecordingRule({
            dryRun: 'All',
            recordingRule: resource,
          }).unwrap();
        }
        setState({ kind: 'success' });
      } catch (err: unknown) {
        setState({
          kind: 'error',
          httpStatus: extractHttpStatus(err),
          message: extractServerMessage(err),
        });
      }
    },
    [ruleKind, createAlertRule, createRecordingRule]
  );

  const reset = useCallback(() => setState({ kind: 'idle' }), []);

  return { state, validate, reset };
}

function extractHttpStatus(err: unknown): number {
  if (err && typeof err === 'object' && 'status' in err && typeof err.status === 'number') {
    return err.status;
  }
  return 0;
}

function extractServerMessage(err: unknown): string {
  if (err && typeof err === 'object' && 'data' in err) {
    const data = err.data;
    if (data && typeof data === 'object' && 'message' in data && typeof data.message === 'string') {
      return data.message;
    }
  }
  return stringifyErrorLike(err);
}
