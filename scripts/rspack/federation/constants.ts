// The remote side rewrites `app/...` to `<HOST_NAME>/app/...`, so these two values and the
// './app/<path>' expose keys must keep this exact shape.
export const HOST_NAME = 'grafana';
export const REMOTE_ENTRY_FILE = 'remoteEntry.js';
export const MANIFEST_FILE = 'mf-manifest.json';

// Remote container names allowed to load exposes from the host.
export const ALLOWED_CONSUMERS = ['grafanaEnterprise'];

// Environment variable that turns the federation host build on. Unset or '0' leaves the
// rspack configs exactly as they are without it.
export const HOST_FLAG = 'GF_MF_HOST';

// Build-time URL of the Enterprise remote's remoteEntry.js. Only read when HOST_FLAG is on.
export const REMOTE_ENTRY_ENV = 'GF_MF_REMOTE_ENTRY';

// Environment variable that makes the federation build emit TypeScript declarations for the exposed modules
// (`@mf-types.zip` and `@mf-types.d.ts`, listed in the manifest). Off by default because tsc adds minutes and gigabytes.
export const DTS_FLAG = 'GF_MF_DTS';
