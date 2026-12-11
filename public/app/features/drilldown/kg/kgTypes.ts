export type KgSeverity = 'critical' | 'warning' | 'info';

/** Higher means more urgent. An entity or insight with no severity ranks below all of these. */
export const SEVERITY_RANK: Record<KgSeverity, number> = { critical: 3, warning: 2, info: 1 };

export interface KgInsight {
  name: string;
  severity?: KgSeverity;
  category?: string;
}

/**
 * A service entity. The same name can exist in many scopes, so identity is type, name, env, site and
 * namespace, and any call that takes an entity needs the scope it was found in.
 */
export interface KgEntity {
  id: number;
  name: string;
  type: string;
  env?: string;
  site?: string;
  namespace?: string;
  serviceType?: string;
  /** The entity's string and number properties, which telemetry mapping configs match against. */
  properties: Record<string, string | number>;
  /** Worst severity among the entity's current insights, undefined when it has none. */
  severity?: KgSeverity;
  insights: KgInsight[];
}

export type KgSearchResult =
  | {
      status: 'ok';
      entities: KgEntity[];
      /** False when the graph holds more matches than the entities returned. */
      complete: boolean;
      /**
       * The backend capped the search at the tenant's result limit, so the entities are a sample and a
       * service with a higher severity may be missing.
       */
      capped: boolean;
    }
  | {
      status: 'error';
      message: string;
      /** Set when the server answered, so the UI can tell a refusal (401, 403) from a network failure. */
      httpStatus?: number;
    };
