import { existsSync, readFileSync } from 'fs';
import path from 'path';

import { setTestFlags } from '@grafana/test-utils/unstable';
import { type DashboardDataDTO } from 'app/types/dashboard';

import { getSceneCreationOptions } from '../pages/DashboardScenePageStateManager';

import {
  getFilesRecursively,
  normalizeBackendOutputForFrontendComparison,
  removeEmptyArrays,
} from './serialization-test-utils';
import { transformSaveModelSchemaV2ToScene } from './transformSaveModelSchemaV2ToScene';
import { transformSaveModelToScene } from './transformSaveModelToScene';
import { transformSceneToSaveModelSchemaV2 } from './transformSceneToSaveModelSchemaV2';

// Mock the config to provide datasource information
jest.mock('@grafana/runtime', () => {
  const mockConfig = {
    ...jest.requireActual('@grafana/runtime').config,
    defaultDatasource: 'default-ds-uid',
    datasources: {
      '-- Grafana --': {
        type: 'grafana',
        uid: '-- Grafana --',
        name: 'Grafana',
        meta: { id: 'grafana' },
      },
      'existing-ref-uid': {
        type: 'prometheus',
        uid: 'existing-ref-uid',
        name: 'Prometheus',
        meta: { id: 'prometheus' },
      },
      'influxdb-uid': {
        type: 'influxdb',
        uid: 'influxdb-uid',
        name: 'InfluxDB',
        meta: { id: 'influxdb' },
      },
      'cloudwatch-uid': {
        type: 'cloudwatch',
        uid: 'cloudwatch-uid',
        name: 'CloudWatch',
        meta: { id: 'cloudwatch' },
      },
      'elasticsearch-uid': {
        type: 'elasticsearch',
        uid: 'elasticsearch-uid',
        name: 'Elasticsearch',
        meta: { id: 'elasticsearch' },
      },
      'loki-uid': {
        type: 'loki',
        uid: 'loki-uid',
        name: 'Loki',
        meta: { id: 'loki' },
      },
      'default-ds-uid': {
        type: 'prometheus',
        uid: 'default-ds-uid',
        name: 'Default Prometheus',
        meta: { id: 'prometheus' },
      },
      'existing-target-uid': {
        type: 'elasticsearch',
        uid: 'existing-target-uid',
        name: 'Elasticsearch Target',
        meta: { id: 'elasticsearch' },
      },
      'non-default-test-ds-uid': {
        type: 'loki',
        uid: 'non-default-test-ds-uid',
        name: 'Loki Test',
        meta: { id: 'loki' },
      },
      '-- Mixed --': {
        type: 'mixed',
        uid: '-- Mixed --',
        name: '-- Mixed --',
        meta: { id: 'mixed' },
      },
    },
    featureToggles: {
      unifiedAlertingEnabled: true,
    },
    dashboardPerformanceMetrics: [],
    quickRanges: [],
    panelSeriesLimit: 1000,
    publicDashboardAccessToken: undefined,
  };

  return {
    ...jest.requireActual('@grafana/runtime'),
    config: mockConfig,
  };
});

/*
 * V1 to V2 Dashboard Transformation Comparison Test
 *
 * This test compares frontend and backend transformations of dashboard data from v1 to v2 format.
 * It uses the same test data as the backend conversion tests and verifies that the frontend
 * transformation produces equivalent results to the backend transformation.
 */

describe('V1 to V2 Dashboard Transformation Comparison', () => {
  beforeEach(() => {
    setTestFlags({ dashboardNewLayouts: true });
    jest.clearAllMocks();

    // Mock console methods to avoid test failures from expected warnings
    jest.spyOn(console, 'error').mockImplementation(() => {});
    jest.spyOn(console, 'warn').mockImplementation(() => {});
  });
  afterEach(() => {
    setTestFlags({});
  });

  const inputDir = path.join(
    __dirname,
    '..',
    '..',
    '..',
    '..',
    '..',
    'apps',
    'dashboard',
    'pkg',
    'migration',
    'conversion',
    'testdata',
    'input'
  );
  const outputDir = path.join(
    __dirname,
    '..',
    '..',
    '..',
    '..',
    '..',
    'apps',
    'dashboard',
    'pkg',
    'migration',
    'conversion',
    'testdata',
    'output'
  );
  const migratedInput = path.join(
    __dirname,
    '..',
    '..',
    '..',
    '..',
    '..',
    'apps',
    'dashboard',
    'pkg',
    'migration',
    'testdata',
    'output',
    'latest_version'
  );
  const migratedOutput = path.join(
    __dirname,
    '..',
    '..',
    '..',
    '..',
    '..',
    'apps',
    'dashboard',
    'pkg',
    'migration',
    'conversion',
    'testdata',
    'migrated_dashboards_output'
  );

  const LATEST_API_VERSION = 'dashboard.grafana.app/v2';

  // Known backend/frontend drift: these files produce different output from the backend
  // conversion vs the frontend transformation. Each entry should be fixed and removed.
  const SKIPPED_FILES: Record<string, string> = {
    // Backend resolves elasticsearch datasource group differently than frontend (falls back to default ds type)
    'migrated_dev_dashboards/datasource-elasticsearch/v1beta1.elasticsearch_complex.v42.json':
      'Backend resolves elasticsearch datasource group differently than frontend',
    'migrated_dev_dashboards/datasource-elasticsearch/v1beta1.elasticsearch_migration.v42.json':
      'Backend resolves elasticsearch datasource group differently than frontend',
    // Backend includes "label": "" on variables, frontend omits empty label
    'migrated_dev_dashboards/datasource-influxdb/v1beta1.influxdb-templated.v42.json':
      'Backend includes empty "label" field on variables, frontend omits it',
    // Backend includes "index" field on threshold steps, frontend omits it
    'migrated_dev_dashboards/panel-bargauge/v1beta1.panel_tests_bar_gauge.v42.json':
      'Backend includes "index" field on threshold steps, frontend omits it',
    // Backend resolves annotation datasource group differently than frontend
    'migrated_dev_dashboards/annotations/v1beta1.annotation-filtering.v42.json':
      'Backend resolves annotation datasource group differently than frontend',
  };

  // The layout of a v1 scene, built without the v2 layout creator, still differs from the backend for these inputs.
  const SKIPPED_V1_SCENE_LAYOUTS: Record<string, string> = {
    'v27.repeated_panels_and_constant_variable.v42.json':
      'Expanded row with nested panels: the v1 scene drops them, the backend keeps them',
    'v31.labels_to_fields_merge.v42.json':
      'Expanded row with nested panels: the v1 scene drops them, the backend keeps them',
    'v32.no_op_migration.v42.json': 'Expanded row with nested panels: the v1 scene drops them, the backend keeps them',
    'v37.legend_normalization.v42.json':
      'Expanded row with nested panels: the v1 scene drops them, the backend keeps them',
    'v38.table_displaymode_comprehensive.v42.json':
      'Expanded row with nested panels: the v1 scene drops them, the backend keeps them',
    'v38.timeseries_table_display_mode.v42.json':
      'Expanded row with nested panels: the v1 scene drops them, the backend keeps them',
    'v39.transform_timeseries_table.v42.json':
      'Expanded row with nested panels: the v1 scene drops them, the backend keeps them',
    'v30.value_mappings_and_tooltip_options.v42.json':
      'Panels after a collapsed row: the v1 scene shows them, the backend moves them into the collapsed row',
    'v34.multiple_stats_cloudwatch.v42.json':
      'Panels after a collapsed row: the v1 scene shows them, the backend moves them into the collapsed row',
    'v42.hidefrom_tooltip.v42.json':
      'Panels after a collapsed row: the v1 scene shows them, the backend moves them into the collapsed row',
  };

  // Reports and snapshots load without the v2 layout creator, so their rows stay SceneGridRow children of the
  // grid. Serializing that v1 scene to v2 must still give the layout of the backend conversion.
  function expectV1SceneLayoutToMatchBackend(
    dashboard: DashboardDataDTO & { snapshot?: unknown },
    backendOutputFilePath: string,
    inputPanels: Parameters<typeof normalizeBackendOutputForFrontendComparison>[1]
  ) {
    const backendOutput = JSON.parse(readFileSync(backendOutputFilePath, 'utf8'));
    const sceneBackend = transformSaveModelSchemaV2ToScene({
      spec: backendOutput.spec,
      metadata: backendOutput.metadata,
      apiVersion: backendOutput.apiVersion,
      access: {},
      kind: 'DashboardWithAccessInfo',
    });
    const backendSpec = normalizeBackendOutputForFrontendComparison(
      transformSceneToSaveModelSchemaV2(sceneBackend, false),
      inputPanels
    );

    const dashboardSpec = { ...dashboard };
    delete dashboardSpec.snapshot;
    const scene = transformSaveModelToScene({
      dashboard: dashboardSpec,
      meta: { isNew: false, canSave: true, canEdit: true, isSnapshot: false, version: 1 },
    });
    const frontendSpec = transformSceneToSaveModelSchemaV2(scene, false);

    expect(removeEmptyArrays(backendSpec.layout)).toEqual(removeEmptyArrays(frontendSpec.layout));
  }

  beforeAll(() => {
    const missing = [!existsSync(outputDir) && outputDir, !existsSync(migratedOutput) && migratedOutput].filter(
      Boolean
    );
    if (missing.length > 0) {
      throw new Error(
        `Golden files not found. Run "make generate-golden-files" from apps/dashboard/ to generate them.\n  Missing: ${missing.join(', ')}`
      );
    }
  });

  // Get v0alpha1 and v1beta1 input files recursively from all subdirectories
  const v1beta1Inputs = getFilesRecursively(inputDir).filter(({ relativePath }) => {
    const fileName = path.basename(relativePath);
    return fileName.startsWith('v1beta1.') && fileName.endsWith('.json');
  });

  v1beta1Inputs.forEach(({ filePath: inputFilePath, relativePath }) => {
    // Calculate output file path for this input
    const relativeDir = path.dirname(relativePath);
    const fileName = path.basename(relativePath);
    const outputFileName = fileName.replace('.json', `.${LATEST_API_VERSION.split('/')[1]}.json`);
    const outputFilePath =
      relativeDir === '.' ? path.join(outputDir, outputFileName) : path.join(outputDir, relativeDir, outputFileName);

    // Include output file name in test description for clarity
    const outputRelativePath = relativeDir === '.' ? outputFileName : path.join(relativeDir, outputFileName);

    it(`compare ${relativePath} → ${outputRelativePath}`, async () => {
      if (SKIPPED_FILES[relativePath]) {
        return;
      }

      // Skip if output file doesn't exist
      if (!existsSync(outputFilePath)) {
        return;
      }

      const jsonInput = JSON.parse(readFileSync(inputFilePath, 'utf8'));

      // Load the backend output
      const backendOutput = JSON.parse(readFileSync(outputFilePath, 'utf8'));
      expect(backendOutput.apiVersion).toBe(LATEST_API_VERSION);

      // Load the backend output into a scene, then transform it back to a save model schema v2
      // This is to ensure that the backend output is the same as the frontend output being loaded by the scene
      const sceneBackend = transformSaveModelSchemaV2ToScene({
        spec: backendOutput.spec,
        metadata: backendOutput.metadata,
        apiVersion: backendOutput.apiVersion,
        access: {},
        kind: 'DashboardWithAccessInfo',
      });
      const backendOutputAfterLoadedByScene = transformSceneToSaveModelSchemaV2(sceneBackend, false);

      // Determine how to extract the dashboard spec:
      // - Files with apiVersion field are API-wrapped (spec contains dashboard)
      // - Files without apiVersion are raw dashboard JSON (entire file is the spec)
      const hasApiVersion = jsonInput.apiVersion !== undefined;
      const dashboardSpec = hasApiVersion ? { ...jsonInput.spec } : { ...jsonInput };
      delete dashboardSpec.snapshot;

      // Wrap in DashboardDTO structure that transformSaveModelToScene expects
      const scene = transformSaveModelToScene(
        {
          dashboard: dashboardSpec,
          meta: {
            isNew: false,
            isFolder: false,
            canSave: true,
            canEdit: true,
            canDelete: false,
            canShare: false,
            canStar: false,
            canAdmin: false,
            isSnapshot: false,
            provisioned: false,
            version: 1,
          },
        },
        undefined,
        getSceneCreationOptions()
      );

      const frontendOutput = transformSceneToSaveModelSchemaV2(scene, false);

      // Verify both outputs have valid spec structures
      expect(frontendOutput).toBeDefined();
      expect(backendOutputAfterLoadedByScene).toBeDefined();

      // Normalize backend output to account for differences in library panel repeat handling
      // Backend sets repeat from library panel definition, frontend only sets it when explicit on instance
      // Get input panels from appropriate location based on file format
      const inputPanels = hasApiVersion ? jsonInput.spec?.panels || [] : jsonInput.panels || [];
      const normalizedBackendOutput = removeEmptyArrays(
        normalizeBackendOutputForFrontendComparison(backendOutputAfterLoadedByScene, inputPanels)
      );

      // Also normalize frontend output to remove schema gap fields and empty arrays
      // (Go backend omits empty arrays due to omitempty, frontend preserves them)
      const normalizedFrontendOutput = removeEmptyArrays(frontendOutput);

      // Compare only the spec structures - this is the core transformation
      expect(normalizedBackendOutput).toEqual(normalizedFrontendOutput);
    });

    it(`compare v1 scene layout ${relativePath} → ${outputRelativePath}`, () => {
      if (!existsSync(outputFilePath)) {
        return;
      }

      const jsonInput = JSON.parse(readFileSync(inputFilePath, 'utf8'));
      const dashboard = jsonInput.apiVersion !== undefined ? jsonInput.spec : jsonInput;
      expectV1SceneLayoutToMatchBackend(dashboard, outputFilePath, dashboard.panels || []);
    });
  });

  // Test migrated dashboards (from migration pipeline output)
  const migratedJsonInputs = getFilesRecursively(migratedInput).filter(({ relativePath }) => {
    return relativePath.endsWith('.json');
  });

  migratedJsonInputs.forEach(({ filePath: inputFilePath, relativePath }) => {
    // Calculate output file path for this input
    const relativeDir = path.dirname(relativePath);
    const fileName = path.basename(relativePath);
    // Strip the ".v{N}" migration target version suffix from the input filename
    // (e.g. "v10.table_thresholds.v42.json" -> "v10.table_thresholds")
    // because the backend now uses the raw input name without the version suffix.
    const baseName = fileName.replace(/\.v\d+\.json$/, '');
    const outputFileName = `v1beta1-mig-${baseName}.${LATEST_API_VERSION.split('/')[1]}.json`;
    const outputFilePath =
      relativeDir === '.'
        ? path.join(migratedOutput, outputFileName)
        : path.join(migratedOutput, relativeDir, outputFileName);

    it(`compare migrated ${relativePath} → ${outputFileName}`, async () => {
      // Read the raw dashboard JSON from migration output (latest_version directory)
      const jsonInput = JSON.parse(readFileSync(inputFilePath, 'utf8'));

      // Load the backend output
      const backendOutput = JSON.parse(readFileSync(outputFilePath, 'utf8'));
      expect(backendOutput.apiVersion).toBe(LATEST_API_VERSION);

      // Load the backend output into a scene, then transform it back to a save model schema v2
      // This is to ensure that the backend output is the same as the frontend output being loaded by the scene
      const sceneBackend = transformSaveModelSchemaV2ToScene({
        spec: backendOutput.spec,
        metadata: backendOutput.metadata,
        apiVersion: backendOutput.apiVersion,
        access: {},
        kind: 'DashboardWithAccessInfo',
      });
      const backendOutputAfterLoadedByScene = transformSceneToSaveModelSchemaV2(sceneBackend, false);

      // Transform using frontend path: raw dashboard JSON -> Scene -> v2beta1
      // These files are raw dashboard JSON (already migrated to v42), not wrapped in v1beta1 API format
      // Remove snapshot field to prevent isSnapshot() from returning true
      const dashboardSpec = { ...jsonInput };
      delete dashboardSpec.snapshot;

      // Wrap in DashboardDTO structure that transformSaveModelToScene expects
      const scene = transformSaveModelToScene(
        {
          dashboard: dashboardSpec,
          meta: {
            isNew: false,
            isFolder: false,
            canSave: true,
            canEdit: true,
            canDelete: false,
            canShare: false,
            canStar: false,
            canAdmin: false,
            isSnapshot: false,
            provisioned: false,
            version: 1,
          },
        },
        undefined,
        getSceneCreationOptions()
      );

      const frontendOutput = transformSceneToSaveModelSchemaV2(scene, false);

      // Verify both outputs have valid spec structures
      expect(frontendOutput).toBeDefined();
      expect(backendOutputAfterLoadedByScene).toBeDefined();

      // Normalize backend output to account for differences in library panel repeat handling
      // Backend sets repeat from library panel definition, frontend only sets it when explicit on instance
      // For migrated dashboards, panels are in the root level, not in spec.panels
      const inputPanels = jsonInput.panels || jsonInput.spec?.panels || [];
      const normalizedBackendOutput = removeEmptyArrays(
        normalizeBackendOutputForFrontendComparison(backendOutputAfterLoadedByScene, inputPanels)
      );

      // Also normalize frontend output to remove schema gap fields and empty arrays
      // (Go backend omits empty arrays due to omitempty, frontend preserves them)
      const normalizedFrontendOutput = removeEmptyArrays(frontendOutput);

      // Compare only the spec structures - this is the core transformation
      expect(normalizedBackendOutput).toEqual(normalizedFrontendOutput);
    });

    it(`compare migrated v1 scene layout ${relativePath} → ${outputFileName}`, () => {
      if (SKIPPED_V1_SCENE_LAYOUTS[relativePath]) {
        return;
      }

      const jsonInput = JSON.parse(readFileSync(inputFilePath, 'utf8'));
      expectV1SceneLayoutToMatchBackend(jsonInput, outputFilePath, jsonInput.panels || jsonInput.spec?.panels || []);
    });
  });
});
