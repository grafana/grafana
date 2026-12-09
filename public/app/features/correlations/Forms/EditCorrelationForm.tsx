import { useEffect } from 'react';

import { useFlagKubernetesCorrelations } from '@grafana/runtime/internal';
import { useUpdateCorrelationMutation } from 'app/api/clients/correlations/v0alpha1';

import { Wizard } from '../components/Wizard/Wizard';
import { type Correlation, type CorrelationInteractionDetails } from '../types';
import { useCorrelations } from '../useCorrelations';
import { generatePartialEditSpec } from '../utils';

import { ConfigureCorrelationBasicInfoForm } from './ConfigureCorrelationBasicInfoForm';
import { ConfigureCorrelationSourceForm } from './ConfigureCorrelationSourceForm';
import { ConfigureCorrelationTargetForm } from './ConfigureCorrelationTargetForm';
import { CorrelationFormNavigation } from './CorrelationFormNavigation';
import { CorrelationsFormContextProvider } from './correlationsFormContext';
import { type EditFormDTO } from './types';

interface Props {
  onUpdated: (details: CorrelationInteractionDetails) => void;
  correlation: Correlation;
  readOnly?: boolean;
}

export const EditCorrelationFormWrapper = ({ onUpdated, correlation, readOnly = false }: Props) => {
  const isKubernetesCorrelationsEnabled = useFlagKubernetesCorrelations();
  if (isKubernetesCorrelationsEnabled) {
    return <EditCorrelationFormAppPlatform onUpdated={onUpdated} correlation={correlation} readOnly={readOnly} />;
  }

  return <EditCorrelationFormLegacy onUpdated={onUpdated} correlation={correlation} readOnly={readOnly} />;
};

const EditCorrelationFormLegacy = ({ onUpdated, correlation, readOnly = false }: Props) => {
  const {
    update: { execute, loading, error, value },
  } = useCorrelations();

  const onSubmit = (data: EditFormDTO) => {
    return execute({ ...data, sourceUID: correlation.sourceUID, uid: correlation.uid });
  };

  useEffect(() => {
    if (!error && !loading && value) {
      onUpdated({
        correlationType: value.type,
        sourceDatasourceType: value.source.type,
        targetDataSourceType: value.type === 'query' ? value.target.type : undefined,
      });
    }
  }, [error, loading, value, onUpdated]);

  return (
    <CorrelationsFormContextProvider data={{ loading, readOnly, correlation }}>
      <Wizard<EditFormDTO>
        defaultValues={correlation}
        pages={[ConfigureCorrelationBasicInfoForm, ConfigureCorrelationTargetForm, ConfigureCorrelationSourceForm]}
        onSubmit={readOnly ? (e) => () => {} : onSubmit}
        navigation={CorrelationFormNavigation}
      />
    </CorrelationsFormContextProvider>
  );
};

const EditCorrelationFormAppPlatform = ({ onUpdated, correlation, readOnly = false }: Props) => {
  const [update, { isLoading, error, data }] = useUpdateCorrelationMutation();

  // we use PATCH/update and build a partial spec here because PUT/replace requires us to specify
  // the full app platform correlation including the api version and metadata,
  // which we do not store in the frontend
  const onSubmit = (data: EditFormDTO) => {
    return update({ name: correlation.uid, patch: { spec: generatePartialEditSpec(data, correlation) } });
  };

  useEffect(() => {
    if (!error && !isLoading && data) {
      onUpdated({
        correlationType: data.spec.type,
        sourceDatasourceType: data.spec.source.group,
        targetDataSourceType: data.spec.target?.group,
      });
    }
  }, [error, onUpdated, isLoading, data]);

  return (
    <CorrelationsFormContextProvider data={{ loading: isLoading, readOnly, correlation }}>
      <Wizard<EditFormDTO>
        defaultValues={correlation}
        pages={[ConfigureCorrelationBasicInfoForm, ConfigureCorrelationTargetForm, ConfigureCorrelationSourceForm]}
        onSubmit={readOnly ? (e) => () => {} : onSubmit}
        navigation={CorrelationFormNavigation}
      />
    </CorrelationsFormContextProvider>
  );
};
