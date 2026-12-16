// Remotes address the host by this container name, so changing it means changing every consumer.
export const HOST_NAME = 'grafana-core';
export const REMOTE_ENTRY_FILE = 'remoteEntry.js';

// Environment variable that turns the federation host build on. Unset, empty, '0' or 'false' leaves the
// rspack configs exactly as they are without it.
export const HOST_FLAG = 'GF_MF_HOST';
