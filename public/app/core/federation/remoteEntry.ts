// Replaced at build time by DefinePlugin (scripts/rspack/federation/config.ts), and only when the
// build has GF_MF_HOST=1 and GF_MF_REMOTE_ENTRY set. In every other build the identifier does not
// exist, so the typeof check is the only safe way to read it.
declare const __GF_MF_REMOTE_ENTRY__: string | undefined;

/**
 * The Enterprise remote's entry URL, or undefined when this build has no remote.
 *
 * The page names the remote when the build it serves ships one (window.__grafana_enterprise_remote,
 * written from the remote manifest next to the assets manifest). That keeps the remote and the host
 * on the same release, the same CDN and the same preview folder. A build-time URL is the fallback for
 * local development, where the remote runs on its own dev server.
 */
export function getEnterpriseRemoteEntry(): string | undefined {
  const fromPage = window.__grafana_enterprise_remote;
  if (typeof fromPage === 'string' && fromPage !== '') {
    // The page gives a path relative to its base URL when assets are not on a CDN. The module loader would
    // otherwise resolve it against the file doing the import, not against the page.
    return new URL(fromPage, document.baseURI).href;
  }

  if (typeof __GF_MF_REMOTE_ENTRY__ === 'string' && __GF_MF_REMOTE_ENTRY__ !== '') {
    return __GF_MF_REMOTE_ENTRY__;
  }
  return undefined;
}
