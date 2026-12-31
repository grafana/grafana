import { createAssistantContextItem } from '@grafana/assistant';
import { t } from '@grafana/i18n';

import { type KgEntity } from '../kg/kgTypes';

import { type AnalysisWindow, type AssistantRequest, toSelectedWindow } from './buildAssistantContext';

export const ASK_ORIGIN = 'grafana/drilldown-home/ask';
export const DEFAULT_ASK_PROMPT = 'What needs my attention right now, and where should I start?';

const TOP_SERVICES = 5;
const INSIGHTS_PER_SERVICE = 3;

const INSTRUCTIONS = [
  'The user asked a question from the Drilldown home page. The services above are what the home page listed, most urgent first.',
  '',
  '- topServices carries the scope of each service. A service name can exist in several scopes, so use the scope when calling tools about a service.',
  '- totalServices counts the services the search returned. When isPartialList is true the search returned only part of the services, so a service that is not listed may exist.',
  '- selectedWindow is the window the home page showed. Use it as the analysis window for this question.',
].join('\n');

export interface AskInput {
  /** What the user typed. Blank input asks the default question and leaves the sending to the user. */
  typed: string;
  /** The services the page lists, most urgent first. The first few go to the Assistant. */
  entities: readonly KgEntity[];
  /** Every service the search returned. The counts come from these, because the page lists only a few. */
  all: readonly KgEntity[];
  /** False when the search returned only part of the services. */
  complete: boolean;
  range: AnalysisWindow;
}

export type AskRequest = AssistantRequest & { autoSend: boolean };

/**
 * What the Assistant receives when the user asks it a question from the home page: the question, and a snapshot
 * of what the page shows. A typed question is sent at once. With nothing typed the Assistant opens on the
 * default question without sending it, so the user can edit it first, as the Knowledge Graph home does.
 */
export function buildAskRequest({ typed, entities, all, complete, range }: AskInput): AskRequest {
  const question = typed.trim();
  const countWith = (severity: KgEntity['severity']) => all.filter((entity) => entity.severity === severity).length;

  return {
    origin: ASK_ORIGIN,
    prompt: question || DEFAULT_ASK_PROMPT,
    autoSend: question.length > 0,
    context: [
      createAssistantContextItem('structured', {
        title: t('drilldown.ask.context-title', 'Drilldown home'),
        bypassLimits: true,
        data: {
          totalServices: all.length,
          criticalServices: countWith('critical'),
          warningServices: countWith('warning'),
          isPartialList: !complete,
          topServices: entities.slice(0, TOP_SERVICES).map((entity) => ({
            name: entity.name,
            scope: { env: entity.env, site: entity.site, namespace: entity.namespace },
            severity: entity.severity,
            insights: entity.insights.slice(0, INSIGHTS_PER_SERVICE).map(({ name, severity }) => ({ name, severity })),
          })),
          selectedWindow: toSelectedWindow(range),
          instructions: INSTRUCTIONS,
        },
      }),
    ],
  };
}
