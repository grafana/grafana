import { useEffect, useRef, useState } from 'react';
import { type UseFormReturn } from 'react-hook-form';

import { type RuleFormValues } from '../../../types/rule-form';
import { parseRuleQualityRejection } from '../../../utils/ruleQualityRejection';

import { getRuleQualityFormFeedback } from './getRuleQualityFormFeedback';

interface Rejection {
  folderUID?: string;
  feedback: ReturnType<typeof getRuleQualityFormFeedback>;
}

export function useRuleQualityRejection({ watch, getValues, setValue }: UseFormReturn<RuleFormValues>, ruleUID = '') {
  const [rejection, setRejection] = useState<Rejection>();
  const formRef = useRef<HTMLFormElement>(null);
  const folderUID = watch('folder')?.uid;
  const qualityFeedback = rejection?.folderUID === folderUID ? rejection?.feedback : undefined;

  useEffect(() => {
    if (qualityFeedback) {
      formRef.current?.querySelector<HTMLElement>('[data-rule-quality-invalid]')?.focus();
    }
  }, [qualityFeedback]);

  function handleRejection(err: unknown, submittedFolderUID?: string) {
    const parsed = parseRuleQualityRejection(err);
    if (!parsed || submittedFolderUID !== getValues('folder')?.uid) {
      return false;
    }

    const feedback = getRuleQualityFormFeedback(parsed, ruleUID);
    if (feedback.annotations.size) {
      const annotations = getValues('annotations');
      const presentKeys = new Set(annotations.map(({ key }) => key.trim()));
      const missingAnnotations = [...feedback.annotations.keys()]
        .filter((key) => !presentKeys.has(key))
        .map((key) => ({ key, value: '' }));
      // Refresh the field array snapshot so required keys are matched at rejection, not while typing.
      setValue('annotations', [...annotations, ...missingAnnotations]);
    }

    setRejection({ feedback, folderUID: submittedFolderUID });
    return true;
  }

  return { qualityFeedback, handleRejection, clearRejection: () => setRejection(undefined), formRef };
}
