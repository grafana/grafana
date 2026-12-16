import { useState } from 'react';

import {
  type AlertRule,
  type RecordingRule,
  generatedAPI as rulesAPI,
} from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { reportInteraction } from '@grafana/runtime';
import { useCreateFolder } from 'app/api/clients/folder/v1beta1/hooks';
import { AnnoKeyFolder } from 'app/features/apiserver/types';
import { type GrafanaPromRuleDTO, type GrafanaPromRuleGroupDTO, PromRuleType } from 'app/types/unified-alerting-dto';

import { K8sLabels } from '../../utils/k8s/constants';

import { type ConversionPlan } from './usePrepareGroupConversion';

export { useConvertGroup };

export type ConversionFailure =
  | { step: 'create-folder'; error: unknown }
  | { step: 'rule-left-group'; rule: GrafanaPromRuleDTO }
  | { step: 'move-rule'; rule: GrafanaPromRuleDTO; error: unknown };

type ConversionProgress =
  | { state: 'idle' | 'running'; movedUids: string[] }
  | { state: 'failed'; movedUids: string[]; failure: ConversionFailure };

interface ConvertGroupOptions {
  group: GrafanaPromRuleGroupDTO;
  plan: ConversionPlan;
  /** Called when every rule moved. */
  onDone: (movedCount: number, folderUid: string) => void;
}

/** Moves the rules one at a time. A retry skips the rules an earlier run already moved. */
function useConvertGroup({ group, plan, onDone }: ConvertGroupOptions) {
  const rules = plan.convertible;
  const [progress, setProgress] = useState<ConversionProgress>({ state: 'idle', movedUids: [] });
  // Folder search may not list a folder this drawer just created, so a retry reuses it instead of creating another.
  const [createdUid, setCreatedUid] = useState<string>();
  const [createFolder] = useCreateFolder();
  const [getAlertRule] = rulesAPI.useLazyGetAlertRuleQuery();
  const [getRecordingRule] = rulesAPI.useLazyGetRecordingRuleQuery();
  const [replaceAlertRule] = rulesAPI.useReplaceAlertRuleMutation();
  const [replaceRecordingRule] = rulesAPI.useReplaceRecordingRuleMutation();

  async function moveRule(rule: GrafanaPromRuleDTO, folderUid: string) {
    const name = rule.uid;
    if (rule.type === PromRuleType.Recording) {
      const resource = await getRecordingRule({ name }).unwrap();
      ensureStillInGroup(resource, group);
      await replaceRecordingRule({ name, recordingRule: toSubfolderRule(resource, folderUid) }).unwrap();
    } else {
      const resource = await getAlertRule({ name }).unwrap();
      ensureStillInGroup(resource, group);
      await replaceAlertRule({ name, alertRule: toSubfolderRule(resource, folderUid) }).unwrap();
    }
  }

  async function convert() {
    // A retry carries on from the previous run's count.
    const moved = new Set(progress.movedUids);
    let movedUids = progress.movedUids;
    const fail = (failure: ConversionFailure) => {
      setProgress({ state: 'failed', movedUids, failure });
      reportConversion({ ruleCount: rules.length, movedCount: movedUids.length, failed: true });
    };
    setProgress({ state: 'running', movedUids });

    let targetUid = plan.existingSubfolderUid ?? createdUid;
    if (!targetUid) {
      try {
        const created = await createFolder({ title: plan.subfolderTitle, parentUid: group.folderUid });
        if (created.error || !created.data) {
          throw created.error;
        }
        targetUid = created.data.uid;
      } catch (error) {
        return fail({ step: 'create-folder', error });
      }
      setCreatedUid(targetUid);
    }
    for (const rule of rules.filter(({ uid }) => !moved.has(uid))) {
      try {
        await moveRule(rule, targetUid);
      } catch (error) {
        return fail(
          error instanceof RuleLeftGroupError ? { step: 'rule-left-group', rule } : { step: 'move-rule', rule, error }
        );
      }
      movedUids = [...movedUids, rule.uid];
      setProgress({ state: 'running', movedUids });
    }
    reportConversion({ ruleCount: rules.length, movedCount: movedUids.length, failed: false });
    onDone(movedUids.length, targetUid);
  }

  return { progress, convert };
}

function reportConversion({
  ruleCount,
  movedCount,
  failed,
}: {
  ruleCount: number;
  movedCount: number;
  failed: boolean;
}) {
  const partial = movedCount > 0 ? 'partial' : 'failed';
  reportInteraction('grafana_alerting_legacy_group_convert', { result: failed ? partial : 'success', ruleCount });
}

class RuleLeftGroupError extends Error {}

// Someone may have moved the rule elsewhere after the drawer opened; saving it would undo their move.
function ensureStillInGroup(resource: AlertRule | RecordingRule, group: GrafanaPromRuleGroupDTO) {
  const { labels, annotations } = resource.metadata;
  if (labels?.[K8sLabels.Group] !== group.name || annotations?.[AnnoKeyFolder] !== group.folderUid) {
    throw new RuleLeftGroupError();
  }
}

/** The rule as it is saved after the move: in the subfolder, and in no group. */
function toSubfolderRule<T extends AlertRule | RecordingRule>(resource: T, folderUid: string): T {
  const { [K8sLabels.Group]: _group, [K8sLabels.GroupIndex]: _index, ...labels } = resource.metadata.labels ?? {};
  return {
    ...resource,
    metadata: {
      ...resource.metadata,
      labels,
      annotations: { ...resource.metadata.annotations, [AnnoKeyFolder]: folderUid },
    },
  };
}
