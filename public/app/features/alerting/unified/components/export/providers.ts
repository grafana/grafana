export type ProvisioningType = 'file' | 'api' | 'terraform' | 'kubernetes';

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

// No formatter: the caller renders the manifest at the indent kubectl expects (2 spaces), and
// re-indenting would make the preview diverge from Copy and Download.
const K8sJsonExportProvider: ExportProvider<'json'> = {
  name: 'JSON',
  exportFormat: 'json',
  type: 'kubernetes',
};

const K8sYamlExportProvider: ExportProvider<'yaml'> = {
  name: 'YAML',
  exportFormat: 'yaml',
  type: 'kubernetes',
};

export const fileAndTerraformExportProviders = {
  [JsonExportProvider.exportFormat]: JsonExportProvider,
  [YamlExportProvider.exportFormat]: YamlExportProvider,
  [HclExportProvider.exportFormat]: HclExportProvider,
} as const;

/**
 * Providers for a Kubernetes-manifest export (YAML + JSON only). HCL/Terraform doesn't apply here —
 * the GMA rule pages export `rules.alerting.grafana.app` resources, which are consumed by `kubectl` /
 * server-side pipelines, not by the Terraform provider.
 */
export const kubernetesExportProviders = {
  [K8sYamlExportProvider.exportFormat]: K8sYamlExportProvider,
  [K8sJsonExportProvider.exportFormat]: K8sJsonExportProvider,
} as const;

export type ExportFormats = keyof typeof fileAndTerraformExportProviders;
export type K8sManifestExportFormats = keyof typeof kubernetesExportProviders;
