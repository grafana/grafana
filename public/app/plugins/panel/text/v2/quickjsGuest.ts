import source from 'handlebars/dist/handlebars.min.js?guest-source';

import { BeforeRenderError } from './beforeRenderError';
import rendererSource from './guestEntry.js?text-panel-runtime';
import { MAX_SOURCE_CHARS } from './limits';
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
  if (template.length > MAX_SOURCE_CHARS) {
    throw new Error('Template and setup exceed 100,000 characters');
  }
  if (template.length + setup.length > MAX_SOURCE_CHARS) {
    throw new BeforeRenderError('Template and setup exceed 100,000 characters.');
  }
  setup = await compileScript(setup);
  // A broken after-render script must leave the rendered template available.
  const afterSource = await compileScript(afterRender).catch(() => 'throw Error("Invalid after-render script")');
  const args = JSON.stringify([template, setup, afterSource]);
  return createGuestFunction(source + '\n' + rendererSource, `createTextRenderer(Handlebars, ...${args})`);
}
