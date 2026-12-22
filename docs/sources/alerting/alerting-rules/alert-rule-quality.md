---
canonical: https://grafana.com/docs/grafana/latest/alerting/alerting-rules/alert-rule-quality/
description: Use Alert Optimizer to define required labels and annotations, review findings, and optionally enforce annotation and label requirements for Grafana-managed alert rules.
keywords:
  - alert optimizer
  - alerting
  - annotations
  - enforcement
  - grafana
  - labels
  - quality
labels:
  products:
    - enterprise
    - cloud
title: Improve alert rule quality with Alert Optimizer
weight: 600
refs:
  configure-rbac:
    - pattern: /docs/grafana/
      destination: /docs/grafana/<GRAFANA_VERSION>/alerting/set-up/configure-rbac/
    - pattern: /docs/grafana-cloud/
      destination: /docs/grafana-cloud/alerting-and-irm/alerting/set-up/configure-rbac/
  labels-and-annotations:
    - pattern: /docs/grafana/
      destination: /docs/grafana/<GRAFANA_VERSION>/alerting/fundamentals/alert-rules/annotation-label/
    - pattern: /docs/grafana-cloud/
      destination: /docs/grafana-cloud/alerting-and-irm/alerting/fundamentals/alert-rules/annotation-label/
  notification-policies:
    - pattern: /docs/grafana/
      destination: /docs/grafana/<GRAFANA_VERSION>/alerting/fundamentals/notifications/notification-policies/
    - pattern: /docs/grafana-cloud/
      destination: /docs/grafana-cloud/alerting-and-irm/alerting/fundamentals/notifications/notification-policies/
  terraform-provisioning:
    - pattern: /docs/grafana/
      destination: /docs/grafana/<GRAFANA_VERSION>/alerting/set-up/provision-alerting-resources/terraform-provisioning/
    - pattern: /docs/grafana-cloud/
      destination: /docs/grafana-cloud/alerting-and-irm/alerting/set-up/provision-alerting-resources/terraform-provisioning/
  http-api-provisioning:
    - pattern: /docs/grafana/
      destination: /docs/grafana/<GRAFANA_VERSION>/alerting/set-up/provision-alerting-resources/http-api-provisioning/
    - pattern: /docs/grafana-cloud/
      destination: /docs/grafana-cloud/alerting-and-irm/alerting/set-up/provision-alerting-resources/http-api-provisioning/
---

# Improve alert rule quality with Alert Optimizer

Alerts are easier to act on when they carry the right context.
A runbook URL helps you investigate an issue, and a team label helps you route your notifications.

Alert Optimizer checks your Grafana-managed alert rules against a quality policy of required labels and annotations, so you can find and fix rules that are missing that context.
With Alert Optimizer, you can:

- Define which labels and annotations your Grafana-managed alert rules must have.
- Find rules that are missing required labels or annotations and update them.
- Optionally block alert rule writes that don't meet selected requirements, including saves in the Grafana rule editor.
- Give a team its own policy for the folders it owns, so teams can hold their rules to different standards.

## Before you begin

Before you begin, check that you have the following permissions in your Grafana organization:

- **Rule access:** Have permission to view the Grafana-managed alert rules you want to assess.
- **Policy permissions:** To manage the Org policy or policies for any team in Grafana, you need `alert.rules.quality:write` and `alert.rules:read`. The organization Admin role includes these permissions. For access based on team membership, refer to [Manage Team policies](#manage-team-policies).
- **Rule updates:** To fix findings, have permission to update the affected rules.
  For provisioned rules, you also need access to their source configuration and permission to reapply it.

For more information about alerting permissions and folder access, refer to [Configure RBAC](ref:configure-rbac).

## Understand policy scope

The _Org policy_ is a single quality policy that applies to Grafana-managed alert rules across all folders in your organization.
Until you configure it, Alert Optimizer has no requirements to check.
You can also give a team its own policy, called a _Team policy_, which applies to the folders that team owns. Refer to [Team policies](#team-policies).
Data source-managed alert rules, recording rules, and alert rules provided by plugins are excluded.

Alert Optimizer reports a finding when a required label or annotation is missing, empty, or contains only whitespace.
The checks do not validate the content itself, they only check for the presence of a particular field.
For example, requiring a runbook URL doesn't check whether the link works.

### Detection and enforcement

You choose a mode for each requirement:

| Mode        | Behavior                                                                                 |
| ----------- | ---------------------------------------------------------------------------------------- |
| Detect-only | Missing values appear as findings but don't block rule creation or updates.              |
| Enforced    | Missing values appear as findings and block rule creation or updates on supported paths. |

Both modes contribute to the quality score.
Enabling enforcement doesn't stop existing rules from evaluating or sending notifications.

### Supported enforcement paths

Grafana enforces quality requirements when you create or update an alert rule in the Grafana rule editor, with Terraform or `kubectl`, or through the ruler API or Alerting provisioning HTTP API.
Grafana also checks provisioning API writes that set the `X-Disable-Provenance` header, including writes from Terraform `grafana_rule_group` resources that set `disable_provenance = true`.
Moving a rule to another folder or evaluation group counts as an update.
The ruler API skips enforcement when pausing a rule is the only change. Resuming a rule can still be rejected.

Grafana doesn't enforce requirements on writes from file provisioning or Git Sync, or on requests to the Prometheus conversion API that don't set `X-Disable-Provenance`.
The resulting rules can still have quality findings.

## Team policies

A Team policy lets a team define what the alert rules in its own folders must carry, without changing the requirements for the rest of the organization.

### When a policy applies

The policy that applies to a rule depends on the folder the rule is saved in.
Grafana checks these policies when a rule is written to a folder through a [supported enforcement path](#supported-enforcement-paths).

- **Team policy:** Applies to every rule written to a folder that the team owns.
- **Org policy:** Applies when no owning team of the folder or any of its ancestors has a Team policy.

A team has at most one Team policy.

### Folder ownership

A team owns a folder when the team is set as the folder's team owner.

Ownership is inherited by subfolders.
A rule in a subfolder is covered by the policies of the teams that own the subfolder and of the teams that own any of its ancestor folders.

A folder can have several owning teams if it was created through the API with multiple owning teams.
A write into such a folder must pass the policies of all of them, so the most restrictive result wins.
One team's lenient policy can't relax another owning team's requirements.

### Team policies and the Org policy

The Org policy applies by default.
A team that has a Team policy is held only to the Team policies that apply to its folders.
A lenient or empty Team policy therefore opts that team's folders out of the Org requirements.

If a team owns a folder but has no Team policy, it doesn't affect which policy applies.

### Rejected writes

A rejected write identifies each affected rule, its folder and, if it belongs to a group, its group.
For each missing field, Grafana names the policies that require it, including policies from teams you don't belong to.
Use these details to [fix a rejected save in Grafana](#fix-a-rejected-save-in-grafana) or update the rule in its source configuration and reapply it.

Team policies change which requirements apply, not the [supported enforcement paths](#supported-enforcement-paths).
Each check keeps its own **Require** setting in its policy.

Grafana evaluates policies when a write happens, using the folder's current owners.

### Manage Team policies

Team members can create or update the policy for their own team through the API without `alert.rules.quality:write`.
Deleting any policy or managing policies across the organization, including the Org policy, requires `alert.rules.quality:write`.

If you have `alert.rules:read` and manage only your own team's policy in Grafana, go to **Alerting** > **Alert rules** > **Alert quality**.
Click **Configure policy**, then click **Configure policy** beside your team under **Team policies**.
Add or update the checks, then click **Save**.

If you have global policy write access, you can create a policy for any team:

1. Go to **Alerting** > **Alert rules** > **Alert quality** and click **Configure policy**.
2. Under **Team policies**, click **New team policy**.
3. Select the **Team** the policy is for.
4. Add the annotation and label checks, as described in [Configure a quality policy](#configure-a-quality-policy), and click **Save**.

To edit an existing Team policy, click **Edit** beside the team's policy. To delete it, click **Delete policy** and confirm.

## Configure a quality policy

Start with detect-only requirements to identify missing information before enabling enforcement.
The following example requires a runbook URL and a `team` label.

To configure the Org policy, follow these steps:

1. Go to **Alerting** > **Alert rules** and select **Alert quality**.
2. Click **Configure policy** to open the **Quality policy** drawer. Under **Org policy**, click **Set up** or **Edit**.
3. Under **Annotation checks**, turn on **Runbook URL**.

   You can also check **Summary** and **Description**.

4. Under **Label checks**, enter `team` and select the matching option.

   You can select keys already used by your rules or add a new key.

5. Keep **Require** off for the checks you add.

   New checks start in detect-only mode.

6. Click **Save**.

   Grafana displays **Policy saved** to confirm the change.

The saved policy identifies rules with missing or empty `runbook_url` annotations or `team` labels.

A policy with no required annotations or labels checks nothing.

You configure the same checks for a Team policy after you select its team. Refer to [Manage Team policies](#manage-team-policies).

## Review alert quality

In Alert Optimizer, the **Alert quality** tab lists rules that don't meet your policy and shows an overall quality score.

To review the findings, follow these steps:

1. Go to **Alerting** > **Alert rules** and select **Alert quality**.
2. Review the **Alert quality score** and the number of rules that need attention.
3. Inspect the missing annotations and labels in the **Findings** list.

Each missing field appears as a badge. To check whether a requirement is enforced or detect-only, hover over its badge.

### Policies in the quality check and score

The **Alert quality** tab checks each rule against the same policies that apply to writes into its folder.
That is the policy of every team that owns the rule's folder or one of its ancestors, or the Org policy when none of those teams has a policy.
The findings and the score use those policies, so a rule in a team's folder isn't reported for requirements that only the Org policy sets.

An empty Team policy leaves its rules with nothing to miss, so they count as meeting the policy.

### Understand the score

The score represents the proportion of assessed rules that meet every configured requirement, on a scale of 0 to 10.
For example, if 8 of 10 rules meet the policy, the score is 8.0.
Grafana rounds the score to one decimal place.

The score measures compliance with your policy, not alert accuracy, severity, or noise. Both detect-only and enforced requirements count toward the score.

Your permissions determine which rules you can view and assess.
Search filters change the findings' list, not the score or the total rule count.
Grafana also displays 10.0 when there are no rules to assess, so check the rule count alongside the score.

## Resolve quality findings

Add meaningful values for the missing fields in each rule.
For the example policy, set `runbook_url` to the rule's runbook URL and `team` to the owning team's name.

Changing label values can affect notification routing.
Choose values that match your team's [notification policies](ref:notification-policies).

### Update provisioned rules

For provisioned rules, make changes in the source configuration so they remain part of your provisioning workflow.

To resolve a finding on a provisioned rule, follow these steps:

1. Use the rule name and folder shown in **Alert quality** to find the rule in its source configuration. If Grafana shows a group, use that too.
2. Add values for the missing annotations and labels.
3. Reapply the configuration through your usual provisioning workflow.
4. Reload the **Alert quality** page and check the rule's findings.

A rule disappears from the findings list when it meets every configured requirement.
If other required fields are still missing, the rule remains in the list with those findings.

### Update rules in Grafana

For rules that you can edit in Grafana, use the **Edit** action on the quality page.

To resolve a finding in the rule editor, follow these steps:

1. Click **Edit** for the affected rule.
2. Fill in the missing annotations and labels in the rule editor.
3. Click **Save**.
4. Return to **Alert quality** and reload the page to check the findings.

### Fix a rejected save in Grafana

When a policy rejects a save in the alert rule editor, Grafana keeps your changes and shows which policies require each missing field next to its input.
Grafana adds inputs for missing annotations or labels as needed and focuses the first input with a quality error.
Enter the missing values, then save the rule again.

The rule editor shows a summary for fields you can't edit inline or for other affected rules.
When you save changes in the rule group editor, Grafana shows a summary instead of inline errors.
The summary lists missing fields and the policies that require them, with links to the affected rules when available.
Follow the links to update those rules, or update their source configuration if they're provisioned, then retry the original change.

Other places that save rules show the same details:

- The **New alert rule** drawer that opens from a panel stays open and lists the rejected rules below the form.
- When you convert a legacy group into a subfolder, Grafana stops at the rule the policy rejects, shows how many rules it moved, and lists the missing fields.
- When a policy rejects pausing or resuming a rule, or pausing or resuming the rules in a folder, Grafana shows a notification that names each rejected rule and its missing fields.

## Optional: Enforce quality requirements

After reviewing and resolving findings, enable enforcement for the requirements you want to apply to [supported rule writes](#supported-enforcement-paths).
You can enforce selected requirements while keeping others detect-only.

To enable enforcement, follow these steps:

1. On the **Alert quality** page, click **Configure policy** and open the policy you want to change.
2. Turn on **Require** beside each check you want to enforce.

   For example, enforce `team` while keeping **Runbook URL** detect-only.
   To enforce every configured check in this policy, click **Require all** instead.

3. Click **Save**.

   Grafana displays **Policy saved** to confirm the change.

### Disable enforcement or remove a requirement

To return a requirement to detect-only, turn off its **Require** control and click **Save**.
To turn off enforcement for every check in the policy, click **Set all to check only**, then click **Save**.
The checks remain in the policy and continue to affect the quality score.

To stop checking a field altogether, turn off its switch under **Annotation checks** or remove its key under **Label checks**, then click **Save**.

## Troubleshoot quality findings and rejected writes

Use the following guidance when you can't access the feature, resolve a finding, or apply a rule change.

| Symptom                                                         | Action                                                                                                                                                                          |
| --------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Alert quality** or **Configure policy** isn't visible.        | Ask your stack administrator to check your [permissions](#before-you-begin) and the feature's availability in your stack.                                                       |
| A rule has no **Edit** action.                                  | If it has a **Provisioned** badge, update its source configuration. Otherwise, check your permission to update rules in that folder.                                            |
| Grafana reports that no quality policy is configured.           | Add at least one requirement in the **Quality policy** drawer and click **Save**. An empty policy doesn't assess any fields.                                                    |
| No findings match your search, but the score is below 10.0.     | Clear **Search** to view all findings. Search filters don't change the score.                                                                                                   |
| A finding remains after enforcement is disabled.                | Detect-only requirements still produce findings. Fill in the missing value or remove the requirement from the policy.                                                           |
| A rule write is rejected by the quality policy.                 | Fill in the missing fields and save again. For a provisioned rule, update the source configuration and reapply it.                                                              |
| A rejection names a team policy that you didn't expect.         | The write goes to a folder, or a subfolder of a folder, owned by that team. Add the fields every named policy lists, or ask an organization administrator to change the policy. |
| A rule in a team's folder isn't checked against the Org policy. | The team has its own policy, which replaces the Org policy for its folders. Review the team's policy.                                                                           |
| A write succeeds despite a quality finding.                     | Check that **Require** is on for that field, the policy is saved, and the write uses a [supported enforcement path](#supported-enforcement-paths).                              |

## Next steps

Use these guides to improve rule context, manage rules as code, and configure access:

- **Rule context:** [Labels and annotations](ref:labels-and-annotations).
- **Provisioning:** [Use Terraform to provision alerting resources](ref:terraform-provisioning).
- **API management:** [Use the HTTP API to manage alerting resources](ref:http-api-provisioning).
- **Permissions:** [Configure RBAC](ref:configure-rbac).
