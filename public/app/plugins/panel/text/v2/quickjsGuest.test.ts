import './mockGuestSources';

import { compileTemplate } from './handlebars';
import { openGuest } from './quickjsGuest';
import recipes from './quickjsRecipes.fixture.json';

const variables = { host: { values: ['alpha', 'beta'], text: 'alpha + beta' } };
const rows = [{ 'hostname.keyword': 'Paris' }, { 'hostname.keyword': 'Paris' }, { 'hostname.keyword': 'Lyon' }];

describe('QuickJS Handlebars', () => {
  it.each([
    [
      '{{#each data}}{{#if (match status "^[Aa]ctive$")}}active{{else}}review{{/if}} {{/each}}',
      '',
      { data: [{ status: 'active' }, { status: 'Active' }, { status: 'not active' }, {}] },
      'active active review review ',
    ],
    ['{{replace name "red" "blue"}}', recipes.replace, { name: 'red sky' }, 'blue sky'],
    ['{{#each (unique data "hostname.keyword")}}{{this}} {{/each}}', recipes.unique, { data: rows }, 'Paris Lyon '],
    [
      '{{{json (parse JSON)}}}',
      recipes.parse,
      { JSON: '{"nested":{"answer":42}}' },
      JSON.stringify({ nested: { answer: 42 } }, null, 2),
    ],
    ['{{#each (variable "host")}}{{this}} {{/each}}{{variableValue "host"}}', '', {}, 'alpha beta alpha + beta'],
  ] as const)('renders %s', async (template, setup, row, expected) => {
    const guest = await openGuest(template, setup);
    try {
      guest.begin();
      expect(guest.render({ row, variables })).toBe(expected);
    } finally {
      guest.dispose();
    }
  });

  it('refreshes values captured by setup', async () => {
    const guest = await openGuest(
      '{{translate "Hello"}} {{tz}} {{browser}} {{{json (range)}}}',
      recipes.translate.replace('= getLocale()', '= context.grafana.getLocale()') +
        '\n' +
        recipes.time.replace('Intl.DateTimeFormat().resolvedOptions().timeZone', 'context.panelData.browserTimeZone')
    );
    try {
      for (const [locale, from, expected] of [
        ['fr', 'Monday', 'Salut'],
        ['de', 'Tuesday', 'Hello'],
      ]) {
        guest.begin();
        expect(
          guest.render({
            row: {},
            variables,
            locale,
            panelData: { timeZone: 'utc', browserTimeZone: 'Europe/Paris', timeRange: { from } },
          })
        ).toBe(expected + ' utc Europe/Paris ' + JSON.stringify({ from }, null, 2));
      }
    } finally {
      guest.dispose();
    }
  });

  it('isolates panel globals and frees each instance independently', async () => {
    const source =
      'globalThis.counter = (globalThis.counter ?? 0) + 1; context.handlebars.registerHelper("counter", () => counter);';
    const first = await openGuest('{{counter}}', source);
    const second = await openGuest('{{counter}}', source);
    try {
      first.begin();
      expect(first.render({ row: {}, variables })).toBe('1');
      expect(first.render({ row: {}, variables })).toBe('2');
      second.begin();
      expect(second.render({ row: {}, variables })).toBe('1');
    } finally {
      first.dispose();
      second.dispose();
    }
    expect(first.alive).toBe(false);
    expect(second.alive).toBe(false);
  });

  it('interrupts runaway setup', async () => {
    const guest = await openGuest('x', 'while(true) {}');
    try {
      guest.begin();
      expect(() => guest.render({ row: {}, variables })).toThrow('execution limits');
    } finally {
      guest.dispose();
    }
  });
});

(process.env.TEXT_QUICKJS_BENCH ? it : it.skip)('measures template engines on identical rows', async () => {
  const rows = Array.from({ length: 100 }, (_, id) => ({ id }));
  for (const perRow of [false, true]) {
    const template = perRow ? '{{id}} ' : '{{#each data}}{{id}} {{/each}}';
    const inputs = perRow ? rows : [{ data: rows }];
    for (const engine of ['interpreter', 'guest']) {
      const start = performance.now();
      const guest = engine === 'guest' ? await openGuest(template, '') : undefined;
      const render = guest
        ? (row: Record<string, unknown>) => guest.render({ row, variables: {} })
        : compileTemplate(template, (s) => s);
      try {
        const times = [];
        for (let i = 0; i < 11; i++) {
          const before = i === 0 ? start : performance.now();
          guest?.begin();
          expect(inputs.map((row) => render(row)).join('')).toBe(rows.map((row) => row.id + ' ').join(''));
          times.push(performance.now() - before);
        }
        process.stdout.write(
          JSON.stringify({ engine, perRow, firstMs: times[0], warmMedianMs: times.slice(1).sort((a, b) => a - b)[5] }) +
            '\n'
        );
      } finally {
        guest?.dispose();
      }
    }
  }
});

it('delivers input values to QuickJS and applies only explicit guest writes', async () => {
  const guest = await openGuest(
    'hello',
    '',
    `
    const input = context.element.querySelector('input[data-input="message"]');
    const reply = context.element.querySelector('[data-ref="reply"]');
    function echo(event) {
      if (this !== event.currentTarget || event.target !== input) throw Error('Unexpected event target');
      reply.textContent = this.value.toUpperCase();
      input.value = '';
      input.removeEventListener('input', echo);
    }
    input.addEventListener('input', echo);
  `
  );
  try {
    guest.begin();
    guest.render({ row: {}, variables: {}, interactionRow: 0 });
    const dispatch = (interaction: unknown) => JSON.parse(guest.render({ interaction }));
    dispatch({
      type: 'mount',
      rows: [{ ref: 'reply', hidden: false, text: '', inputs: [{ name: 'message', value: '' }] }],
      invalid: false,
    });
    expect(dispatch({ type: 'input', row: 0, name: 'message', value: 'hello' })).toEqual([
      { row: 0, hidden: false, text: 'HELLO', inputs: [{ name: 'message', value: '' }] },
    ]);
    expect(dispatch({ type: 'input', row: 0, name: 'message', value: 'next' })).toEqual([
      { row: 0, hidden: false, text: 'HELLO' },
    ]);
  } finally {
    guest.dispose();
  }
});
