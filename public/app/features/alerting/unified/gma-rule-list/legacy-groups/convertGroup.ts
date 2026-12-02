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

export { useConvertGroup };

const GROUP_LABEL = 'grafana.com/group';
const GROUP_INDEX_LABEL = 'grafana.com/group-index';

interface ConversionProgress {
  state: 'idle' | 'running' | 'failed';
  movedUids: string[];
  error?: unknown;
  /** The rule whose save failed; unset when creating the folder failed. */
  failedRule?: GrafanaPromRuleDTO;
}

interface ConvertGroupOptions {
  group: GrafanaPromRuleGroupDTO;
  subfolderTitle: string;
  rules: GrafanaPromRuleDTO[];
  /** The subfolder, when it exists; otherwise the run creates it. */
  folderUid?: string;
  /** Called when every rule moved. */
  onDone: (movedCount: number, folderUid: string) => void;
}

/** Moves the rules one at a time. A retry skips the rules an earlier run already moved. */
function useConvertGroup({ group, subfolderTitle, rules, folderUid, onDone }: ConvertGroupOptions) {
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
      await replaceRecordingRule({ name, recordingRule: toSubfolderRule(resource, folderUid) }).unwrap();
    } else {
      const resource = await getAlertRule({ name }).unwrap();
      await replaceAlertRule({ name, alertRule: toSubfolderRule(resource, folderUid) }).unwrap();
    }
  }

  async function convert() {
    // A retry carries on from the previous run's count.
    let current: ConversionProgress = { ...progress, state: 'running', error: undefined, failedRule: undefined };
    let movingRule: GrafanaPromRuleDTO | undefined;
    const moved = new Set(progress.movedUids);
    setProgress(current);
    try {
      let targetUid = folderUid ?? createdUid;
      if (!targetUid) {
        const created = await createFolder({ title: subfolderTitle, parentUid: group.folderUid });
        if (created.error || !created.data) {
          throw created.error;
        }
        targetUid = created.data.uid;
        setCreatedUid(targetUid);
      }
      for (const rule of rules.filter(({ uid }) => !moved.has(uid))) {
        movingRule = rule;
        await moveRule(rule, targetUid);
        current = { ...current, movedUids: [...current.movedUids, rule.uid] };
        setProgress(current);
      }
      reportConversion(current, rules.length);
      onDone(current.movedUids.length, targetUid);
    } catch (error) {
      current = { ...current, state: 'failed', error, failedRule: movingRule };
      setProgress(current);
      reportConversion(current, rules.length);
    }
  }

  return { progress, convert };
}

function reportConversion(progress: ConversionProgress, ruleCount: number) {
  const partial = progress.movedUids.length > 0 ? 'partial' : 'failed';
  reportInteraction('grafana_alerting_legacy_group_convert', {
    result: progress.state === 'failed' ? partial : 'success',
    ruleCount,
  });
}

/** The rule as it is saved after the move: in the subfolder, and in no group. */
function toSubfolderRule<T extends AlertRule | RecordingRule>(resource: T, folderUid: string): T {
  const { [GROUP_LABEL]: _group, [GROUP_INDEX_LABEL]: _index, ...labels } = resource.metadata.labels ?? {};
  return {
    ...resource,
    metadata: {
      ...resource.metadata,
      labels,
      annotations: { ...resource.metadata.annotations, [AnnoKeyFolder]: folderUid },
    },
  };
}
