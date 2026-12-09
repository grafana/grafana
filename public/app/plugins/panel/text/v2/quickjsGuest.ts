import source from 'handlebars/dist/handlebars.min.js?guest-source';

import { BeforeRenderError } from './beforeRenderError';
import { createGuestFunction } from './quickjsRuntime';

async function compileScript(source: string) {
  if (!source) {
    return '';
  }
  const { scriptDiagnostic } = await import('./scriptSyntax');
  const diagnostic = scriptDiagnostic(source);
  if (diagnostic) {
    throw new BeforeRenderError(diagnostic.message);
  }
  const { transform } = await import('sucrase');
  try {
    return transform(source, { transforms: ['typescript'], disableESTransforms: true }).code;
  } catch {
    throw new BeforeRenderError('Invalid script syntax.');
  }
}

export async function openGuest(template: string, setup: string, afterRender = '') {
  if (template.length > 100_000) {
    throw new Error('Template and setup exceed 100,000 characters');
  }
  if (template.length + setup.length > 100_000) {
    throw new BeforeRenderError('Template and setup exceed 100,000 characters.');
  }
  setup = await compileScript(setup);
  // A broken after-render script must leave the rendered template available.
  const afterSource = await compileScript(afterRender).catch(() => 'throw Error("Invalid after-render script")');
  const shim = afterRender ? (await import('./guestDisclosure?text-panel-runtime')).default : '';
  return createGuestFunction(
    source + '\n' + shim,
    `(() => {
      const env = Handlebars.create();
      const spec = Function('return (' + env.precompile(${JSON.stringify(template)}) + ')')();
      const compiled = env.template(spec);
      const afterSource = ${JSON.stringify(afterSource)};
      let after;
      const interactions = afterSource && createTextInteractions(context => {
        after ??= Function('context', afterSource);
        after(context);
      });
      let setup;
      try { setup = Function('context', ${JSON.stringify(setup)}); } catch { return () => false; }
      return input => {
        const payload = JSON.parse(input);
        if (payload.release) { interactions.release(); return ''; }
        if (payload.interaction) return JSON.stringify(interactions.dispatch(payload.interaction));
        const { row, panelData, variables, locale, frame, perRow, display = [], interactionRow } = payload;
        if (!perRow && row && typeof row === 'object' && !row.frames && Array.isArray(row.data)) {
          row.frames = frame ? [{ name: frame.name, refId: frame.refId, data: row.data }] : [];
        }
        const registry = Handlebars.create();
        const truthy = value => Boolean(value) && !Handlebars.Utils.isEmpty(value);
        registry.registerHelper({
          match: (value, pattern) => new RegExp(String(pattern ?? '')).test(String(value ?? '')),
          eq: (a,b) => a === b,
          unlessEq: (a,b) => a !== b,
          and: (...args) => args.slice(0,-1).every(truthy),
          or: (...args) => args.slice(0,-1).some(truthy),
          not: value => !truthy(value),
        });
        const formats = new WeakMap();
        const rows = perRow ? [row] : row?.data;
        if (Array.isArray(rows)) rows.forEach((item, index) => {
          if (item && typeof item === 'object') formats.set(item, display[index]);
        });
        if (!perRow) row?.frames?.[0]?.data?.forEach?.((item, index) => {
          if (item && typeof item === 'object') formats.set(item, display[index]);
        });
        registry.registerHelper('display', function(...args) {
          const options = args.pop();
          const [name, property] = args;
          const record = formats.get(options.hash.row ?? this);
          const field = record && Object.hasOwn(record, name) ? record[name] : undefined;
          const value = args.length === 0 ? this.display : property ? (field && Object.hasOwn(field, property) ? field[property] : undefined) : field;
          if (options.fn) return registry.helpers.with.call(this, value, options);
          if (!field || property || args.length === 0) return value;
          return (field.prefix ?? '') + field.text + (field.suffix ?? '');
        });
        registry.registerHelper('json', value => JSON.stringify(value, null, 2));
        registry.registerHelper('variable', name => variables[name]?.values ?? []);
        registry.registerHelper('variableValue', name => variables[name]?.text ?? '');
        try {
          const context = { handlebars: registry, data: perRow ? row : row?.data, dataFrame: frame && { ...frame, data: rows }, panelData, grafana: { getLocale: () => locale, replaceVariables: token => {
            const name = Object.keys(variables).find(key => token === '$' + key || token === '$' + '{' + key + '}');
            return name ? variables[name].text : token;
          } } };
          setup(context);
          if (interactionRow !== undefined) interactions.remember(interactionRow, context);
        } catch { return false; }
        const output = compiled(row, { helpers: registry.helpers });
        return output.length > 100000 ? output.slice(0, 100001) : output;
      };
    })()`
  );
}
