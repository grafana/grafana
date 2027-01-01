import { useMemo } from 'react';

import { useListContactPoints } from '@grafana/alerting/unstable';
import { Trans, t } from '@grafana/i18n';
import { type AlertmanagerConfig } from 'app/plugins/datasource/alertmanager/types';

import { GRAFANA_RULES_SOURCE_NAME } from '../../utils/constants';
import { createContactPointSearchLink, makeEditContactPointLink, makeEditTimeIntervalLink } from '../../utils/misc';
import { createRelativeUrl } from '../../utils/url';

import { type AccordionSection, InhibitionRuleRow, ResourceRow } from './ResourceAccordion';
import {
  type StagedExtraConfig,
  encodeRouteMatchersQuery,
  getReceiverIntegrationTypes,
  summarizeMatchRecord,
  summarizeRouteMatchers,
} from './stagedConfig';
import { useParsedStagedConfig } from './useParsedStagedConfig';

const GRAFANA_AM = { alertmanager: GRAFANA_RULES_SOURCE_NAME };

// Attempt to construct the contact point view page by UID, falling back to searching the contact points
// list by title when it's unknown.
function makeViewContactPointLink(title: string, uid?: string): string {
  return uid
    ? makeEditContactPointLink(uid, GRAFANA_AM)
    : createContactPointSearchLink(title, GRAFANA_RULES_SOURCE_NAME);
}

// The staged config only knows time interval names, so the edit route resolves the name to the resource itself.
function makeViewTimeIntervalLink(name: string): string {
  return makeEditTimeIntervalLink(name, GRAFANA_AM);
}

// Templates are addressed by a hashed UID that can't be derived from the name, so we link to the
// templates list where the imported template appears (read-only) rather than a per-item detail page.
function makeViewTemplatesLink(): string {
  return createRelativeUrl('/alerting/notifications/templates', GRAFANA_AM);
}

/**
 * Filter the notification policies page to the staged config's own routing tree — the staged import is
 * exposed as a managed tree named after the config identifier — and, when there are matchers, to a single
 * policy within it. Without `includeTree` the page lists every tree, live ones included.
 */
function makeViewPolicyLink(treeName: string, matchers: string): string {
  return createRelativeUrl('/alerting/routes', {
    ...GRAFANA_AM,
    includeTree: treeName,
    ...(matchers ? { queryString: matchers } : {}),
  });
}

interface RoutingTreeMetaProps {
  /** Nullable to match `Route['receiver']`, which the Alertmanager config may omit or null out. */
  receiver?: string | null;
  routeCount: number;
}

/**
 * Contact point and size of the imported routing tree. Counts direct children only, matching what the
 * notification policies page shows for the tree, so the number doesn't change when View is followed.
 */
function RoutingTreeMeta({ receiver, routeCount }: RoutingTreeMetaProps) {
  const receiverPrefix = receiver ? `→ ${receiver} · ` : '';
  return (
    <>
      {receiverPrefix}
      <Trans
        i18nKey="alerting.settings.import.policy-tree-routes"
        count={routeCount}
        tOptions={{ defaultValue_one: '{{count}} route', defaultValue_other: '{{count}} routes' }}
      >
        {'{{count}}'} route
      </Trans>
    </>
  );
}

/**
 * The staged config's resources as accordion sections, one per kind that has any.
 * Returns `undefined` when the config can't be parsed.
 */
export function useStagedConfigSections(
  stagedConfig: StagedExtraConfig,
  liveConfig?: AlertmanagerConfig
): AccordionSection[] | undefined {
  const parsed = useParsedStagedConfig(stagedConfig, liveConfig);
  const { data: contactPoints } = useListContactPoints({}, { skip: !parsed?.config.receivers?.length });
  const receiverUidsByTitle = useMemo(
    () => new Map((contactPoints?.items ?? []).map((item) => [item.spec.title, item.metadata.name])),
    [contactPoints]
  );

  if (!parsed) {
    return undefined;
  }

  const { config, summary, receiverLinkNames, timeIntervalLinkNames } = parsed;
  const receivers = config.receivers ?? [];
  const childRoutes = config.route?.routes ?? [];
  const inhibitRules = config.inhibit_rules ?? [];

  const sections: AccordionSection[] = [];

  if (receivers.length > 0) {
    sections.push({
      key: 'contact-points',
      icon: 'at',
      label: t('alerting.settings.import.section.contact-points', 'Contact points'),
      count: receivers.length,
      content: receivers.map((receiver, index) => (
        <ResourceRow
          key={receiverLinkNames[index]}
          label={receiver.name}
          meta={getReceiverIntegrationTypes(receiver).join(', ')}
          href={makeViewContactPointLink(receiverLinkNames[index], receiverUidsByTitle.get(receiverLinkNames[index]))}
        />
      )),
    });
  }

  if (summary.hasRoutingTree) {
    sections.push({
      key: 'notification-policy',
      icon: 'sitemap',
      // One import contributes exactly one routing tree — the backend adds it as a managed route named after
      // the identifier rather than merging it into the default policy.
      label: t('alerting.settings.import.section.notification-policy', 'Notification policy'),
      count: 1,
      content: (
        <>
          <ResourceRow
            label={stagedConfig.identifier}
            meta={<RoutingTreeMeta receiver={config.route?.receiver} routeCount={childRoutes.length} />}
            href={makeViewPolicyLink(stagedConfig.identifier, '')}
          />
          {childRoutes.map((route, index) => {
            const matchers = summarizeRouteMatchers(route);
            return (
              <ResourceRow
                key={`${matchers}|${route.receiver ?? ''}|${index}`}
                indented
                label={matchers || t('alerting.settings.import.no-matchers', '(no matchers)')}
                meta={route.receiver ? `→ ${route.receiver}` : undefined}
                href={makeViewPolicyLink(stagedConfig.identifier, encodeRouteMatchersQuery(route))}
              />
            );
          })}
        </>
      ),
    });
  }

  if (summary.templates.length > 0) {
    sections.push({
      key: 'templates',
      icon: 'file-alt',
      label: t('alerting.settings.import.section.templates', 'Templates'),
      count: summary.templates.length,
      content: summary.templates.map((name) => <ResourceRow key={name} label={name} href={makeViewTemplatesLink()} />),
    });
  }

  if (summary.timeIntervals.length > 0) {
    sections.push({
      key: 'time-intervals',
      icon: 'history',
      label: t('alerting.settings.import.section.time-intervals', 'Time intervals'),
      count: summary.timeIntervals.length,
      content: summary.timeIntervals.map((name, index) => (
        <ResourceRow
          key={timeIntervalLinkNames[index]}
          label={name}
          href={makeViewTimeIntervalLink(timeIntervalLinkNames[index])}
        />
      )),
    });
  }

  if (inhibitRules.length > 0) {
    sections.push({
      key: 'inhibition-rules',
      icon: 'shield',
      label: t('alerting.settings.import.section.inhibition-rules', 'Inhibition rules'),
      count: inhibitRules.length,
      // Inhibition rules are raw Alertmanager config with no dedicated management page, so we show
      // their details inline (source → target, and the labels that must be equal) rather than a link.
      content: inhibitRules.map((rule, index) => {
        const source = summarizeMatchRecord(rule.source_match, rule.source_match_re, rule.source_matchers);
        const target = summarizeMatchRecord(rule.target_match, rule.target_match_re, rule.target_matchers);
        return (
          <InhibitionRuleRow
            key={`${source}|${target}|${index}`}
            source={source}
            target={target}
            equalLabels={rule.equal}
          />
        );
      }),
    });
  }

  return sections;
}
