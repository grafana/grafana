import { config } from '@grafana/runtime';

type SandboxEligibilityCheckParams = {
  pluginId: string;
};

type SandboxEnabledCheck = (params: SandboxEligibilityCheckParams) => Promise<boolean>;

// The Plugin Frontend Sandbox is deprecated and disabled pending removal.
// @ts-expect-error - dead shim preserved so Enterprise setSandboxEnabledCheck() compiles
// eslint-disable-next-line @typescript-eslint/no-unused-vars
let sandboxEnabledCheck: SandboxEnabledCheck = isPluginFrontendSandboxEnabled;

export function setSandboxEnabledCheck(checker: SandboxEnabledCheck) {
  sandboxEnabledCheck = checker;
}

export async function shouldLoadPluginInFrontendSandbox(_params: SandboxEligibilityCheckParams): Promise<boolean> {
  return false;
}

export async function isPluginFrontendSandboxEligible(_params: SandboxEligibilityCheckParams): Promise<boolean> {
  return false;
}

export async function isPluginFrontendSandboxEnabled({ pluginId }: SandboxEligibilityCheckParams): Promise<boolean> {
  return Boolean(config.enableFrontendSandboxForPlugins?.includes(pluginId));
}
