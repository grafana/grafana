import { loadRemote, registerRemotes } from '@module-federation/enhanced/runtime';

import { type LanguageDefinition, type LocaleFileLoader } from '../internationalization/constants';

// Must match `name` in the remote build and ALLOWED_CONSUMERS in scripts/rspack/federation/constants.ts.
export const EXTENSIONS_REMOTE_NAME = 'grafanaExtensions';

// Waiting longer than this for the remote means the app stays on a blank page, so boot continues without it.
export const DEFAULT_REMOTE_TIMEOUT_MS = 10_000;

export interface ExtensionsInit {
  // May return a promise, so a page that needs no extensions state (the login page) can skip loading it.
  addExtensionReducers(): void | Promise<void>;
  // Registers what the first render needs and returns a promise for the rest (routes, share tabs, report
  // and template registrations). The host awaits it after the store exists and before it renders.
  init(): void | Promise<void>;
}

export interface ExtensionsLocales {
  LOCALE_EXTENSIONS: Record<string, LocaleFileLoader>;
  ENTERPRISE_I18N_NAMESPACE: string;
}

export interface ExtensionsRemote {
  // Never rejects. Resolves once the reducers are registered, or registering failed or timed out.
  addExtensionReducers(): Promise<void>;
  // Never rejects. Resolves once the deferred part has finished, failed, or timed out.
  init(): Promise<void>;
}

export interface LoadExtensionsRemoteOptions {
  entry: string;
  // Mutated in place when the remote loads: its locale loaders are added to each language.
  languages: LanguageDefinition[];
  // Mutated in place: the remote's i18n namespace is appended.
  namespaces: string[];
  timeoutMs?: number;
}

class RemoteTimeoutError extends Error {}

// Module Federation writes mf-manifest.json next to the container. Registering the remote through it, and not
// through the container file, is what lets the Module Federation devtools list the remote's modules, shared
// packages and dependencies. The runtime reads the container's location from the manifest.
export function toManifestEntry(entry: string): string {
  const url = new URL(entry, document.baseURI);
  return /\.m?js$/.test(url.pathname) ? new URL('mf-manifest.json', url).href : entry;
}

function withTimeout<T>(promise: Promise<T>, timeoutMs: number, what: string): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const timeout = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new RemoteTimeoutError(`${what} timed out after ${timeoutMs} ms`)), timeoutMs);
  });
  return Promise.race([promise, timeout]).finally(() => clearTimeout(timer));
}

const CONTINUING_WITHOUT = 'Continuing without the extensions frontend.';
const CONTINUING_PARTIAL = 'Continuing with the extension registrations that completed before the failure.';

function warn(message: string, error?: unknown, continuation = CONTINUING_WITHOUT) {
  const reason = error instanceof Error ? `: ${error.message}` : '';
  console.warn(`[federation] ${message}${reason}. ${continuation}`, error ?? '');
}

/**
 * Loads the extensions frontend as a Module Federation remote. Never rejects: when the remote is
 * unreachable, slow, or malformed it logs a warning and returns undefined, and the app boots as OSS-only.
 *
 * Both modules are loaded before anything is applied, so a failure leaves languages and namespaces untouched.
 * Must run after OpenFeature is initialised (the extensions read it when they register) and before i18n.
 */
export async function loadExtensionsRemote(
  options: LoadExtensionsRemoteOptions
): Promise<ExtensionsRemote | undefined> {
  const { entry, languages, namespaces, timeoutMs = DEFAULT_REMOTE_TIMEOUT_MS } = options;

  try {
    // After a timeout the pending import may still settle later. Nothing is applied until both modules
    // arrive in time, so a late result is dropped.
    const [locales, extensions] = await withTimeout(
      (async () => {
        registerRemotes([{ name: EXTENSIONS_REMOTE_NAME, entry: toManifestEntry(entry), type: 'module' }]);
        return Promise.all([
          loadRemote<ExtensionsLocales>(`${EXTENSIONS_REMOTE_NAME}/locales`),
          loadRemote<ExtensionsInit>(`${EXTENSIONS_REMOTE_NAME}/init`),
        ]);
      })(),
      timeoutMs,
      `Loading the extensions remote from ${entry}`
    );

    if (!extensions || typeof extensions.addExtensionReducers !== 'function' || typeof extensions.init !== 'function') {
      throw new Error('The remote does not export addExtensionReducers and init');
    }
    if (!locales || typeof locales.ENTERPRISE_I18N_NAMESPACE !== 'string' || !locales.LOCALE_EXTENSIONS) {
      throw new Error('The remote does not export LOCALE_EXTENSIONS and ENTERPRISE_I18N_NAMESPACE');
    }

    for (const language of languages) {
      const loader = locales.LOCALE_EXTENSIONS[language.code];
      if (loader) {
        language.loader[locales.ENTERPRISE_I18N_NAMESPACE] = loader;
      }
    }
    if (!namespaces.includes(locales.ENTERPRISE_I18N_NAMESPACE)) {
      namespaces.push(locales.ENTERPRISE_I18N_NAMESPACE);
    }

    // init registers routes and components that use the reducers and middleware, so it must not run
    // when registering them failed: those components would crash the app.
    let reducersRegistered: Promise<boolean> = Promise.resolve(true);
    return {
      addExtensionReducers: () => {
        reducersRegistered = registerReducers(() => extensions.addExtensionReducers(), timeoutMs);
        return reducersRegistered.then(() => undefined);
      },
      init: async () => {
        if (!(await reducersRegistered)) {
          warn('Skipping the extensions init because addExtensionReducers failed', undefined, CONTINUING_PARTIAL);
          return;
        }
        // A failure or timeout here leaves the reducers and the registrations that already ran in place and
        // skips the rest: the app renders with OSS behaviour plus what the extensions registered before it failed.
        // After a timeout the pending import may still settle and register its routes later, which is harmless
        // because routes are read on each render.
        await runAsyncStep('init', () =>
          withTimeout(Promise.resolve(extensions.init()), timeoutMs, 'The extensions init')
        );
      },
    };
  } catch (err) {
    warn(`Could not load the extensions remote from ${entry}`, err);
    return undefined;
  }
}

// Runs in the app's own boot sequence: a throw or a hang must not stop it.
async function registerReducers(step: () => void | Promise<void>, timeoutMs: number): Promise<boolean> {
  try {
    await withTimeout(Promise.resolve().then(step), timeoutMs, 'The extensions addExtensionReducers');
    return true;
  } catch (err) {
    warn('The extensions remote threw in addExtensionReducers', err);
    return false;
  }
}

async function runAsyncStep(name: string, step: () => Promise<void>): Promise<void> {
  try {
    await step();
  } catch (err) {
    warn(`The extensions remote threw in ${name}`, err, CONTINUING_PARTIAL);
  }
}
