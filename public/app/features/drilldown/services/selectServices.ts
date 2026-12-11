import { type KgEntity } from '../kg/kgTypes';
import { filterByScope, NO_SCOPE, type ScopeChoice } from '../scope/scope';

import { type PinnedService } from './pinnedService';

/** How many services the page lists. */
export const SERVICE_LIMIT = 3;

/** The identity the pin stores for an entity: its name and the scope it was found in. */
export function toPin(entity: KgEntity): PinnedService {
  return { name: entity.name, env: entity.env, site: entity.site, namespace: entity.namespace };
}

/**
 * The first entity the pin stands for. A pin matches on its name and on every scope field it has, so a pin stored
 * without a site stands for the same service at any site and then takes the most urgent one.
 */
export function findPinned(entities: readonly KgEntity[], pin: PinnedService): KgEntity | undefined {
  return entities.find(
    (entity) =>
      entity.name === pin.name &&
      (pin.env === undefined || pin.env === entity.env) &&
      (pin.site === undefined || pin.site === entity.site) &&
      (pin.namespace === undefined || pin.namespace === entity.namespace)
  );
}

export interface SelectServicesInput {
  /** Every service the unnamed search returned, most urgent first. */
  all: readonly KgEntity[];
  /** Services found by name for the pin, when the pinned service is not in `all`. */
  pinLookup?: readonly KgEntity[];
  pin?: PinnedService;
  /** The services a search by name matched, most urgent first. Present while the user has a search. */
  matches?: readonly KgEntity[];
  /** The cluster and namespace the user chose. Only services found there are listed, the pinned one and matches included. */
  scope?: ScopeChoice;
}

export interface SelectedServices {
  entities: KgEntity[];
  /** The service the user searched last: the first match of a search, otherwise the pinned service. */
  lastSearchedId?: number;
}

/**
 * Chooses the services to list. The services the user asked for come first: the matches of a search, or else the
 * pinned service. The most urgent of the rest fill the list up to the limit.
 */
export function selectServices({
  all,
  pinLookup = [],
  pin,
  matches,
  scope = NO_SCOPE,
}: SelectServicesInput): SelectedServices {
  const inScope = filterByScope(all, scope);
  const lead = matches
    ? filterByScope(matches, scope)
    : [pin ? findPinned([...inScope, ...filterByScope(pinLookup, scope)], pin) : undefined].flatMap(
        (found) => found ?? []
      );
  const leadIds = new Set(lead.map((entity) => entity.id));
  const rest = inScope.filter((entity) => !leadIds.has(entity.id));

  return {
    entities: [...lead, ...rest].slice(0, SERVICE_LIMIT),
    lastSearchedId: lead[0]?.id,
  };
}
