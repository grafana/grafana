import {
  check,
  placementFor,
  reduce,
  SINGLE_PANEL_POLICY,
  type Slot,
  type SlotAction,
  type SlotEntry,
  type SlotEnv,
  type SlotList,
  type SlotPolicy,
} from './extensionSidebarSlots';
import { getComponentIdFromComponentMeta } from './extensionSidebarUtils';

const ASSISTANT = 'grafana-assistant-app';
const assistant = getComponentIdFromComponentMeta(ASSISTANT, 'chat');
const assistantOther = getComponentIdFromComponentMeta(ASSISTANT, 'other');
const pathfinder = getComponentIdFromComponentMeta('grafana-pathfinder-app', 'guide');
const dash = getComponentIdFromComponentMeta('grafana-dash-app', 'dash');
const TWO: SlotPolicy = { cap: 2 };

type Picks = { presentation: 'docked' | 'floating'; dockSide: 'left' | 'right' | 'bottom' };

/** Every flag on, and each plugin opening docked on the right unless a test says otherwise. */
function envWith(over: Partial<SlotEnv> = {}, pick: Partial<Picks> = {}): SlotEnv {
  return {
    canFloat: true,
    canPlace: true,
    override: false,
    picks: () => ({ presentation: 'docked', dockSide: 'right', ...pick }),
    ...over,
  };
}

const entry = (componentId: string, slot: Slot, extra: Partial<SlotEntry> = {}): SlotEntry => ({
  componentId,
  slot,
  ...extra,
});
const open = (componentId: string, props?: Record<string, unknown>): SlotAction => ({
  type: 'open',
  componentId,
  props,
});
const slots = (list: SlotList) =>
  list.map((e) => `${e.componentId === assistant ? 'A' : e.componentId === pathfinder ? 'P' : '?'}:${e.slot}`);

describe('extensionSidebarSlots', () => {
  describe('one sidebar at a time', () => {
    it('opens a sidebar where its picks put it, and carries its props', () => {
      const env = envWith({}, { dockSide: 'left' });

      expect(reduce([], open(assistant, { a: 1 }), env)).toEqual([entry(assistant, 'left', { props: { a: 1 } })]);
      expect(placementFor(ASSISTANT, envWith({}, { presentation: 'floating' }))).toBe('floating');
    });

    it('replaces the open sidebar with the one that opens, which stays where its picks put it', () => {
      const env = envWith();
      const first = reduce([], open(assistant), env);

      expect(slots(reduce(first, open(pathfinder), env))).toEqual(['P:right']);
      expect(slots(reduce(first, open(assistant, { b: 2 }), env))).toEqual(['A:right']);
    });

    it('docks a plugin that cannot float or pick a side on the right, whatever the picks and flags say', () => {
      const env = envWith({}, { presentation: 'floating', dockSide: 'left' });

      expect(reduce([], open(dash), env)).toEqual([entry(dash, 'right')]);
    });

    it('closes what is open, or only the named component, and keeps the list when nothing closes', () => {
      const list = reduce([], open(assistant), envWith());

      expect(reduce(list, { type: 'close' }, envWith())).toEqual([]);
      expect(reduce(list, { type: 'close', componentId: assistant }, envWith())).toEqual([]);
      expect(reduce(list, { type: 'close', componentId: pathfinder }, envWith())).toBe(list);
    });

    it('closes what the plugins do not offer, and keeps what they do', () => {
      const list = reduce([], open(assistant), envWith());

      expect(reduce(list, { type: 'offered', isOffered: () => false }, envWith())).toEqual([]);
      expect(reduce(list, { type: 'offered', isOffered: (id) => id === assistant }, envWith())).toBe(list);
    });

    it('restores the sidebar a page load had open where its picks put it now', () => {
      expect(
        slots(reduce([], { type: 'restore', componentIds: [assistant] }, envWith({}, { dockSide: 'bottom' })))
      ).toEqual(['A:bottom']);
    });
  });

  describe('the slots', () => {
    it.each(['right', 'left', 'bottom'] as const)('evicts the holder of %s when a sidebar opens onto it', (side) => {
      const env = envWith({}, { dockSide: side });
      const held = reduce([], open(assistant), env, TWO);

      expect(slots(held)).toEqual([`A:${side}`]);
      expect(slots(reduce(held, open(assistantOther), env, TWO))).toEqual([`?:${side}`]);
    });

    it('evicts the holder of an edge when a sidebar is restored onto it', () => {
      const env = envWith();
      const restored = reduce([], { type: 'restore', componentIds: [pathfinder, assistant] }, env, TWO);

      expect(slots(restored)).toEqual(['A:right']);
    });

    it('keeps what the edge does not hold when a sidebar takes it', () => {
      const withFloating = reduce([], open(assistant), envWith({}, { presentation: 'floating' }), TWO);
      const both = reduce(withFloating, open(pathfinder), envWith(), TWO);

      expect(slots(both)).toEqual(['A:floating', 'P:right']);
    });

    it('closes only what the held slot displaces when a sidebar opens at the cap, not a second sidebar', () => {
      const both = reduce(
        reduce([], open(assistant), envWith({}, { dockSide: 'left' }), TWO),
        open(pathfinder),
        envWith(),
        TWO
      );
      expect(slots(both)).toEqual(['A:left', 'P:right']);

      expect(slots(reduce(both, open(dash), envWith(), TWO))).toEqual(['A:left', '?:right']);
    });

    it('floats one sidebar: the next to float replaces it', () => {
      const env = envWith({}, { presentation: 'floating' });
      const first = reduce([], open(assistant), env, TWO);

      expect(slots(reduce(first, open(assistantOther), env, TWO))).toEqual(['?:floating']);
    });

    it('refuses a slot its plugin cannot use, and passes a list that keeps the rules unchanged', () => {
      const list: SlotList = [entry(dash, 'left')];

      expect(check(list, envWith(), SINGLE_PANEL_POLICY)).toEqual([]);
      const fine: SlotList = [entry(assistant, 'right')];
      expect(check(fine, envWith(), SINGLE_PANEL_POLICY)).toBe(fine);
    });

    it('drops the older entry that breaks a rule', () => {
      const crowded = [entry(pathfinder, 'right'), entry(assistant, 'right'), entry(dash, 'left')];

      expect(check(crowded, envWith(), TWO).map((e) => e.componentId)).toEqual([assistant]);
    });
  });

  describe('every action, in every mode', () => {
    const ids = [assistant, assistantOther, pathfinder, dash];
    const modes: Array<Pick<SlotEnv, 'canFloat' | 'canPlace' | 'override'>> = [
      { canFloat: false, canPlace: false, override: false },
      { canFloat: true, canPlace: false, override: false },
      { canFloat: true, canPlace: true, override: false },
      { canFloat: false, canPlace: false, override: true },
    ];

    // A small seeded generator, so a failure repeats.
    function random(seed: number) {
      let state = seed;
      return (n: number) => {
        state = (state * 1664525 + 1013904223) % 4294967296;
        return Math.floor((state / 4294967296) * n);
      };
    }

    it.each(modes.flatMap((mode) => [SINGLE_PANEL_POLICY, TWO].map((policy) => [mode, policy] as const)))(
      'keeps the rules after each step (%j, cap %j)',
      (mode, policy) => {
        for (let seed = 1; seed <= 60; seed++) {
          const next = random(seed);
          let list: SlotList = [];
          for (let step = 0; step < 30; step++) {
            const env = envWith(mode, {
              presentation: next(2) === 0 ? 'floating' : 'docked',
              dockSide: (['left', 'right', 'bottom'] as const)[next(3)],
            });
            const id = ids[next(ids.length)];
            // The offers this step's action uses; the check below reads the same set.
            const offered = ids.filter(() => next(3) > 0);
            const actions: SlotAction[] = [
              open(id),
              { type: 'close', componentId: id },
              { type: 'close' },
              { type: 'offered', isOffered: (candidate) => offered.includes(candidate) },
              { type: 'restore', componentIds: ids.filter(() => next(2) === 0) },
            ];
            const action = actions[next(actions.length)];
            list = reduce(list, action, env, policy);

            expect(check(list, env, policy)).toBe(list);
            expect(list.length).toBeLessThanOrEqual(policy.cap);
            expect(new Set(list.map((e) => e.componentId)).size).toBe(list.length);
            expect(new Set(list.map((e) => e.slot)).size).toBe(list.length);
            list.forEach((e) => {
              expect(e.slot !== 'floating' || env.canFloat || env.override).toBe(true);
              expect(!['left', 'bottom'].includes(e.slot) || env.canPlace).toBe(true);
            });
            if (action.type === 'offered') {
              expect(offered).toEqual(expect.arrayContaining(list.map((e) => e.componentId)));
            }
          }
        }
      }
    );
  });
});
