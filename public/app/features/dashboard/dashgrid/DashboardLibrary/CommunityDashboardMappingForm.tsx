import { useBooleanFlagValue } from '@openfeature/react-sdk';
import { useEffect, useMemo, useState } from 'react';

import { type DataSourceInstanceSettings } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { useDataSourceInstanceList } from '@grafana/runtime';
import { Stack, Text, Button, Alert, Field, Input, Box } from '@grafana/ui';
import { DataSourcePicker } from 'app/features/datasources/components/picker/DataSourcePicker';
import { type DashboardInput, type DataSourceInput } from 'app/features/manage-dashboards/types';

import { useTrackingContext } from './TrackingContext';
import { NewDashboardLibraryInteractions } from './analytics/main';
import { type ContentKind } from './constants';
import { DashboardLibraryInteractions } from './interactions';
import { type InputMapping, mapConstantInputs, mapUserSelectedDatasources } from './utils/autoMapDatasources';

interface Props {
  unmappedDsInputs: DataSourceInput[];
  constantInputs: DashboardInput[];
  existingMappings: InputMapping[];
  onBack: () => void;
  /** A returned promise keeps the button busy until it settles. */
  onPreview: (allMappings: InputMapping[]) => void | Promise<void>;
  dashboardName: string;
  libraryItemId: string;
  contentKind: ContentKind;
  datasourceTypes: string[];
}

interface UserSelectedDatasourceMappings {
  name: string;
  pluginId: string;
  datasource: DataSourceInstanceSettings | undefined;
}

export const CommunityDashboardMappingForm = ({
  unmappedDsInputs,
  constantInputs,
  existingMappings,
  onBack,
  onPreview,
  dashboardName,
  libraryItemId,
  contentKind,
  datasourceTypes,
}: Props) => {
  const isAnalyticsFrameworkEnabled = useBooleanFlagValue('analyticsFramework', true);

  const { sourceEntryPoint, eventLocation } = useTrackingContext();
  const [isOpening, setIsOpening] = useState(false);

  // Auto-mapped datasources (`existingMappings`) only carry the uid; we resolve them to a
  // friendly name for the alert below. Building a uid→name map from the full list keeps
  // this to a single async lookup regardless of how many mappings exist.
  const { items: allDatasources } = useDataSourceInstanceList();
  const datasourceNameByUid = useMemo(() => {
    const map = new Map<string, string>();
    for (const ds of allDatasources) {
      map.set(ds.uid, ds.name);
    }
    return map;
  }, [allDatasources]);

  // Track mapping form shown on mount
  useEffect(() => {
    isAnalyticsFrameworkEnabled
      ? NewDashboardLibraryInteractions.mappingFormShown({
          contentKind,
          datasourceTypes,
          libraryItemId,
          libraryItemTitle: dashboardName,
          sourceEntryPoint,
          eventLocation,
          unmappedDsInputsCount: unmappedDsInputs.length,
          constantInputsCount: constantInputs.length,
        })
      : DashboardLibraryInteractions.mappingFormShown({
          contentKind,
          datasourceTypes,
          libraryItemId,
          libraryItemTitle: dashboardName,
          sourceEntryPoint,
          eventLocation,
          unmappedDsInputsCount: unmappedDsInputs.length,
          constantInputsCount: constantInputs.length,
        });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const [userSelectedDsMappings, setUserSelectedDsMappings] = useState<Record<string, UserSelectedDatasourceMappings>>(
    () => {
      // Initialize with existing unmapped inputs
      return unmappedDsInputs.reduce<Record<string, UserSelectedDatasourceMappings>>((acc, input) => {
        const unmappedInput = {
          name: input.name,
          pluginId: input.pluginId,
          datasource: undefined,
        };
        acc[input.name] = unmappedInput;
        return acc;
      }, {});
    }
  );

  const [constantValues, setConstantValues] = useState<Record<string, string>>(() => {
    // Initialize with default values from constantInputs
    return constantInputs.reduce<Record<string, string>>((acc, input) => {
      acc[input.name] = input.value;
      return acc;
    }, {});
  });

  const onDatasourceSelect = (inputName: string, datasource: DataSourceInstanceSettings) => {
    setUserSelectedDsMappings((prev) => ({
      ...prev,
      [inputName]: {
        ...prev[inputName],
        datasource,
      },
    }));
  };

  const onConstantChange = (inputName: string, value: string) => {
    setConstantValues((prev) => ({
      ...prev,
      [inputName]: value,
    }));
  };

  const onPreviewClick = async () => {
    if (isOpening) {
      return;
    }
    // Track mapping form completion
    isAnalyticsFrameworkEnabled
      ? NewDashboardLibraryInteractions.mappingFormCompleted({
          contentKind,
          datasourceTypes,
          libraryItemId,
          libraryItemTitle: dashboardName,
          sourceEntryPoint,
          eventLocation,
          userMappedCount: unmappedDsInputs.length,
          autoMappedCount: existingMappings.length,
        })
      : DashboardLibraryInteractions.mappingFormCompleted({
          contentKind,
          datasourceTypes,
          libraryItemId,
          libraryItemTitle: dashboardName,
          sourceEntryPoint,
          eventLocation,
          userMappedCount: unmappedDsInputs.length,
          autoMappedCount: existingMappings.length,
        });

    // Combine all mappings:
    // 1. Existing auto-mapped datasources
    // 2. User-selected datasources
    // 3. Constant values (user-edited or defaults)

    const userSelectedDatasources = mapUserSelectedDatasources(unmappedDsInputs, userSelectedDsMappings);

    const constantMappings = mapConstantInputs(constantInputs, constantValues);

    const allMappings = [...existingMappings, ...userSelectedDatasources, ...constantMappings];
    setIsOpening(true);
    try {
      await onPreview(allMappings);
    } finally {
      setIsOpening(false);
    }
  };

  // Check if all unmapped datasource inputs have been mapped by user
  // Constants are optional (have default values)
  const allDatasourcesMapped = unmappedDsInputs.every((input) => userSelectedDsMappings[input.name]?.datasource);

  return (
    <Stack direction="column" gap={3} height="100%" justifyContent="space-between">
      <Stack direction="column" gap={3}>
        <Text element="p" color="secondary">
          <Trans i18nKey="dashboard-library.community-mapping-form.description">
            This dashboard requires datasource configuration. Select datasources for each input below.
          </Trans>
        </Text>

        {existingMappings.length > 0 && (
          <Alert title="" severity="info">
            <Stack direction="column" gap={1}>
              <Text>
                <Trans
                  i18nKey="dashboard-library.community-mapping-form.auto-mapped"
                  count={existingMappings.length}
                  tOptions={{
                    defaultValue_one: '{{count}} datasources were automatically configured:',
                    defaultValue_other: '{{count}} datasources were automatically configured:',
                  }}
                >
                  {{ count: existingMappings.length }} datasources were automatically configured:
                </Trans>
              </Text>
              <Text color="secondary">
                {existingMappings
                  .map((mapping) => `${mapping.pluginId} → ${datasourceNameByUid.get(mapping.value) || mapping.value}`)
                  .join(' | ')}
              </Text>
            </Stack>
          </Alert>
        )}

        {unmappedDsInputs.length > 0 && (
          <Stack direction="column" gap={2}>
            <Text element="h4" weight="medium">
              <Trans i18nKey="dashboard-library.community-mapping-form.datasources-title">
                Datasource Configuration
              </Trans>
            </Text>
            {unmappedDsInputs.map((input) => {
              const selectedDatasource = userSelectedDsMappings[input.name]?.datasource;

              return (
                <Field
                  key={input.name}
                  label={input.label || input.name}
                  description={input.description}
                  invalid={false}
                  noMargin
                >
                  <DataSourcePicker
                    onChange={(ds) => onDatasourceSelect(input.name, ds)}
                    current={selectedDatasource?.uid}
                    noDefault={true}
                    placeholder={
                      input.info || t('dashboard-library.community-mapping-select-datasource', 'Select a datasource')
                    }
                    pluginId={input.pluginId}
                  />
                </Field>
              );
            })}
          </Stack>
        )}

        {constantInputs.length > 0 && (
          <Stack direction="column" gap={2}>
            <Text element="h4" weight="medium">
              <Trans i18nKey="dashboard-library.community-mapping-form.constants-title">Dashboard Variables</Trans>
            </Text>
            {constantInputs.map((input) => (
              <Field
                key={input.name}
                label={input.label || input.name}
                description={input.description || input.info}
                noMargin
              >
                <Input
                  value={constantValues[input.name] || ''}
                  onChange={(e) => onConstantChange(input.name, e.currentTarget.value)}
                  placeholder={input.value}
                />
              </Field>
            ))}
          </Stack>
        )}
      </Stack>

      <Box paddingBottom={3}>
        <Stack direction="row" justifyContent="space-between" gap={2}>
          <Button variant="secondary" icon="arrow-left" onClick={onBack}>
            <Trans i18nKey="dashboard-library.community-mapping-form.back">Back to dashboards</Trans>
          </Button>
          <Button
            onClick={onPreviewClick}
            disabled={!allDatasourcesMapped || isOpening}
            icon={isOpening ? 'spinner' : undefined}
          >
            <Trans i18nKey="dashboard-library.community-mapping-form.preview">Preview dashboard</Trans>
          </Button>
        </Stack>
      </Box>
    </Stack>
  );
};
