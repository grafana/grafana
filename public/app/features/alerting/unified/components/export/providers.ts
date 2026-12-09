export type ProvisioningType = 'file' | 'api' | 'terraform';

export interface ExportProvider<TFormat> {
  name: string;
  exportFormat: TFormat;
  type: ProvisioningType;
  formatter?: (raw: string) => string;
}

const JsonExportProvider: ExportProvider<'json'> = {
  name: 'JSON',
  exportFormat: 'json',
  type: 'file',
  formatter: (raw: string) => {
    try {
      return JSON.stringify(JSON.parse(raw), null, 4);
    } catch (e) {
      return raw;
    }
  },
};

const YamlExportProvider: ExportProvider<'yaml'> = {
  name: 'YAML',
  exportFormat: 'yaml',
  type: 'file',
};

export const HclExportProvider: ExportProvider<'hcl'> = {
  name: 'Terraform (HCL)',
  exportFormat: 'hcl',
  type: 'terraform',
};

export const allGrafanaExportProviders = {
  [JsonExportProvider.exportFormat]: JsonExportProvider,
  [YamlExportProvider.exportFormat]: YamlExportProvider,
  [HclExportProvider.exportFormat]: HclExportProvider,
} as const;

/**
 * Providers for a Kubernetes-manifest export (YAML + JSON only). HCL/Terraform doesn't apply here —
 * the GMA rule pages export `rules.alerting.grafana.app` resources, which are consumed by `kubectl` /
 * server-side pipelines, not by the Terraform provider.
 */
export const k8sManifestExportProviders = {
  [YamlExportProvider.exportFormat]: YamlExportProvider,
  [JsonExportProvider.exportFormat]: JsonExportProvider,
} as const;

export type ExportFormats = keyof typeof allGrafanaExportProviders;
