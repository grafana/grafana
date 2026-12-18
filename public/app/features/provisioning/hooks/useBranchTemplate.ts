import { useMemo } from 'react';

import { type RepositoryView } from 'app/api/clients/provisioning/v0alpha1';

import {
  type BranchTemplateVars,
  generateBranchToken,
  isBranchTemplateEnforced,
  renderBranchName,
} from '../utils/branchName';

import { useTemplateAutofill } from './useTemplateAutofill';

interface UseBranchTemplateArgs {
  repository: RepositoryView | undefined;
  vars: BranchTemplateVars;
  /** The current ref creates a branch. The template only names new branches. */
  isNewBranch: boolean;
  /** Current value of the `ref` field. */
  value: string;
  /** True once the user edited the field. The template is a default, so it never replaces an edit. */
  isDirty: boolean;
  /** Must not mark the field dirty, or the auto-fill would read as a user edit. */
  setBranch: (value: string) => void;
  /** The pull-request branch the resource was opened from, unless the refs show it doesn't exist. The
   *  pull request may have been opened outside Grafana, so an enforced template still allows it. */
  prBranch?: string;
}

/**
 * Renders repository.branchOptions.nameTemplate into a branch name the form can offer, pre-fills the
 * branch ("ref") field with it, and reports whether the name is enforced (not editable). The template
 * names a branch the commit creates, so it only fills a ref that is a new branch. An enforced template
 * still leaves the configured branch (when the repository allows the write workflow) and the
 * pull-request branch the resource was opened from selectable.
 */
export function useBranchTemplate({
  repository,
  vars,
  isNewBranch,
  value,
  isDirty,
  setBranch,
  prBranch,
}: UseBranchTemplateArgs): { locked: boolean; templateBranch: string } {
  // One token per drawer open; stable across re-renders so the name doesn't churn as vars change.
  const random = useMemo(() => generateBranchToken(), []);

  const enforce = isBranchTemplateEnforced(repository);
  const canBranch = repository?.workflows?.includes('branch') ?? false;
  const canWrite = repository?.workflows?.includes('write') ?? false;
  // '' for a blank template, one that sanitises away (e.g. an all-punctuation title), or a repository
  // without the branch workflow: the field is left alone and never locked, so the user can still set
  // a valid branch.
  const rendered = canBranch ? renderBranchName(repository?.branchOptions?.nameTemplate, { ...vars, random }) : '';
  const locked = enforce && Boolean(rendered);

  // Existing branches an enforced template still allows; every other ref gets the template name.
  const keepsBranch =
    (canWrite && value === repository?.branch) || (canBranch && Boolean(prBranch) && value === prBranch);

  useTemplateAutofill({
    // An enforced template names every other branch, so it applies before the refs confirm the ref is new.
    active: enforce ? !keepsBranch : isNewBranch,
    rendered,
    value,
    // The enforced field only offers the allowed branches and the template, so a diverging value is a
    // form reset (the Save drawer re-runs reset on parent re-renders), never an edit: keep re-applying
    // instead of freezing.
    isDirty: !enforce && isDirty,
    setValue: setBranch,
  });

  return { locked, templateBranch: rendered };
}
