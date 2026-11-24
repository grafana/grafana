// Runs in the browser, before the host app. Keep it free of build-time imports.

export interface ResolveArgs {
  id?: string;
  expose?: string;
  remoteInfo?: { name?: string; entry?: string };
  origin?: { options?: { name?: string } };
}

export interface HostGuardOptions {
  hostName: string;
  allowedConsumers: readonly string[];
  // True when the URL is this host's own container entry (remoteEntry.js or its manifest).
  isHostEntry: (entry: string) => boolean;
}

export function createHostGuard({ hostName, allowedConsumers, isHostEntry }: HostGuardOptions) {
  return {
    name: 'grafana-host-guard',
    afterResolve<T extends ResolveArgs>(args: T): T {
      const info = args.remoteInfo;
      // Matching the container name and the entry URL means a consumer cannot get around the
      // check by registering this host under a different alias.
      const targetsHost = info?.name === hostName || (info?.entry !== undefined && isHostEntry(info.entry));
      if (!targetsHost) {
        return args;
      }

      // A consumer's container init resolves '.', which is not an exposed module.
      if (args.expose === '.') {
        return args;
      }

      const consumer = args.origin?.options?.name;
      if (consumer === undefined || !allowedConsumers.includes(consumer)) {
        throw new Error(`[${hostName}] Consumer "${consumer}" may not load "${args.expose}".`);
      }
      return args;
    },
  };
}
