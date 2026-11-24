import { registerGlobalPlugins } from '@module-federation/enhanced/runtime';

import { ALLOWED_CONSUMERS, HOST_NAME, MANIFEST_FILE, REMOTE_ENTRY_FILE } from './constants.ts';
import { createHostGuard } from './guard.ts';

// Entry used instead of public/app/index.ts when the federation host build is on. The guard has to
// be registered before any remote can create a consumer instance, so the real entry loads
// afterwards through a dynamic import.
// Resolved at runtime from where this bundle was loaded. `new URL('./', import.meta.url)` is
// rewritten by rspack into an asset request, so the build's public path is used instead.
const hostDir = new URL(__webpack_public_path__, document.baseURI).href;

registerGlobalPlugins([
  createHostGuard({
    hostName: HOST_NAME,
    allowedConsumers: ALLOWED_CONSUMERS,
    isHostEntry: (entry) => {
      const url = new URL(entry, document.baseURI);
      const file = url.pathname.slice(url.pathname.lastIndexOf('/') + 1);
      return new URL('./', url).href === hostDir && (file === REMOTE_ENTRY_FILE || file === MANIFEST_FILE);
    },
  }),
]);

// public/app/index.ts sets this flag, but now only after the dynamic import resolves. window.onload can
// fire first, and index.html then shows its "failed to load" message until the app mounts.
window.__grafana_app_bundle_loaded = true;

import('../../../public/app/index.ts').catch((err) => {
  window.__grafana_app_bundle_loaded = false;
  window.__grafana_load_failed?.(err);
  throw err;
});
