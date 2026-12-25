import { type ChatContextItem, createAssistantContextItem } from '@grafana/assistant';

import { type KgEntity, type KgInsight } from '../kg/kgTypes';

export const RECOMMENDATION_ORIGIN = 'grafana/drilldown-home/recommendation';

export interface AnalysisWindow {
  /** Epoch milliseconds. */
  startMs: number;
  endMs: number;
}

export interface AssistantRequest {
  prompt: string;
  context: ChatContextItem[];
  origin: string;
}

/** The window in the shape the Assistant reads: epoch milliseconds and RFC 3339 times. */
export function toSelectedWindow({ startMs, endMs }: AnalysisWindow) {
  return {
    from: startMs,
    to: endMs,
    fromRfc3339: new Date(startMs).toISOString(),
    toRfc3339: new Date(endMs).toISOString(),
  };
}

type RequestEntity = Pick<KgEntity, 'name' | 'type' | 'env' | 'site' | 'namespace' | 'properties'>;

// The Assistant's tools take an entity with its own scope, so only the parts the entity has are sent. An entity
// with no scope sends none, because a scope that does not match the entity returns no data.
function entityScope(entity: RequestEntity): { env?: string; site?: string; namespace?: string } | undefined {
  const scope = {
    ...(entity.env ? { env: entity.env } : {}),
    ...(entity.site ? { site: entity.site } : {}),
    ...(entity.namespace ? { namespace: entity.namespace } : {}),
  };
  return Object.keys(scope).length > 0 ? scope : undefined;
}

const INSTRUCTIONS = [
  'The user clicked Analyze on a recommendation on the Drilldown home page. The insight above is the subject of the question.',
  '',
  '- The entity in this context, with its scope, is the one to analyze. Its scope takes precedence over any scope in the page context for tool calls about it.',
  '- selectedWindow is the window the home page showed. Use it as the analysis window for this question.',
].join('\n');

/**
 * What the Assistant receives when the user analyzes one insight on a service: a prompt, the entity with its
 * own scope, and the insight with the window the page showed. The Assistant picks its own mode, so its full
 * set of tools stays available. Only fields the home page holds are sent, so the instructions mention only those.
 */
export function buildInsightRequest(
  entity: RequestEntity,
  insight: KgInsight,
  range: AnalysisWindow
): AssistantRequest {
  const scope = entityScope(entity);

  return {
    origin: RECOMMENDATION_ORIGIN,
    prompt: `Analyze the insight "${insight.name}" for entity ${entity.name} (${entity.type}). Focus on its health, assertions, and related issues. Restrict the analysis to the selected window from the attached context.`,
    context: [
      createAssistantContextItem('entity', {
        type: entity.type,
        name: entity.name,
        scope,
        properties: entity.properties,
      }),
      createAssistantContextItem('structured', {
        title: `Insight: ${insight.name}`,
        bypassLimits: true,
        data: {
          insight: { name: insight.name, category: insight.category, severity: insight.severity },
          entity: { name: entity.name, type: entity.type, scope },
          selectedWindow: toSelectedWindow(range),
          instructions: INSTRUCTIONS,
        },
      }),
    ],
  };
}
