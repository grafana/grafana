// Replaced at build time by DefinePlugin (scripts/rspack/federation/config.ts), and only when the
// build has GF_MF_HOST=1 and GF_MF_REMOTE_ENTRY set. In every other build the identifier does not
// exist, so the typeof check is the only safe way to read it.
declare const __GF_MF_REMOTE_ENTRY__: string | undefined;

/** The Enterprise remote's entry URL, or undefined when remote loading is not configured for this build. */
export function getEnterpriseRemoteEntry(): string | undefined {
  if (typeof __GF_MF_REMOTE_ENTRY__ === 'string' && __GF_MF_REMOTE_ENTRY__ !== '') {
    return __GF_MF_REMOTE_ENTRY__;
  }
  return undefined;
}
