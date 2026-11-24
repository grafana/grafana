export type SandboxEligibilityCheckParams = {
  pluginId: string;
};

export type SandboxEnabledCheck = (params: SandboxEligibilityCheckParams) => Promise<boolean>;

// Lives apart from sandboxPluginLoaderRegistry so that registering a check does not load the registry and its imports.
let sandboxEnabledCheck: SandboxEnabledCheck | undefined;

/**
 * We allow core extensions to register their own
 * sandbox enabled checks.
 */
export function setSandboxEnabledCheck(checker: SandboxEnabledCheck) {
  sandboxEnabledCheck = checker;
}

export function getSandboxEnabledCheck() {
  return sandboxEnabledCheck;
}
