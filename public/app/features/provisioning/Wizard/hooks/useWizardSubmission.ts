import { useCallback, useState } from 'react';
import { type UseFormReturn } from 'react-hook-form';

import { t } from '@grafana/i18n';
import { isFetchError } from '@grafana/runtime';
import { type RepositorySpec, useLazyGetConnectionQuery } from 'app/api/clients/provisioning/v0alpha1';

import { type RepositorySecureChanges } from '../../hooks/useCreateOrUpdateRepository';
import { dataToSpec, deriveSigningKeySecret } from '../../utils/data';
import { extractFormErrors, getFormErrors } from '../../utils/getFormErrors';
import { type Step } from '../Stepper';
import { type StepStatusInfo, type WizardFormData, type WizardStep } from '../types';

export interface UseWizardSubmissionParams {
  activeStep: WizardStep;
  currentStepConfig: Step<WizardStep> | undefined;
  methods: UseFormReturn<WizardFormData>;
  submitData: (
    spec: RepositorySpec,
    secureChanges?: RepositorySecureChanges
  ) => Promise<{ data?: { metadata?: { name?: string }; spec?: RepositorySpec }; error?: unknown }>;
  setStepStatusInfo: (info: StepStatusInfo) => void;
  onSuccess: () => void;
}

export interface UseWizardSubmissionReturn {
  isSubmitting: boolean;
  handleSubmit: () => Promise<void>;
}

export function useWizardSubmission({
  activeStep,
  currentStepConfig,
  methods,
  submitData,
  setStepStatusInfo,
  onSuccess,
}: UseWizardSubmissionParams): UseWizardSubmissionReturn {
  const [isSubmitting, setIsSubmitting] = useState(false);
  const { setValue } = methods;
  const [fetchConnection] = useLazyGetConnectionQuery();

  const repositoryRequestFailed = t(
    'provisioning.provisioning-wizard.on-submit.title.repository-request-failed',
    'Repository request failed'
  );
  const repositoryConnectionFailed = t(
    'provisioning.provisioning-wizard.on-submit.title.repository-connection-failed',
    'Repository connection failed'
  );

  const handleSubmit = useCallback(async () => {
    const { getValues, trigger, setError } = methods;
    const formData = getValues();

    if (currentStepConfig?.submitOnNext) {
      setStepStatusInfo({ status: 'idle' });
      const fieldsToValidate =
        activeStep === 'connection' || activeStep === 'authType'
          ? (['repository'] as const)
          : (['repository', 'repository.title'] as const);

      const isValid = await trigger(fieldsToValidate);

      if (!isValid) {
        return;
      }

      setIsSubmitting(true);
      try {
        const connectionName = formData.githubAuthType !== 'pat' ? formData.githubApp?.connectionName : undefined;
        let repository = formData.repository;
        if (connectionName) {
          // The backend rejects a repository that keeps webhooks on when its connection disables
          // them. Ask the server instead of relying on connection data the steps loaded, which can
          // still be loading or stale. If the lookup fails, the backend still enforces the rule.
          // Only the saved spec is changed, not the form, so a later submit with PAT or another
          // connection doesn't inherit the forced value.
          const { data: connection } = await fetchConnection({ name: connectionName });
          if (connection?.spec?.webhook?.disabled) {
            repository = { ...repository, webhook: { ...repository.webhook, disabled: true } };
          }
        }
        const spec = dataToSpec(repository, connectionName);
        const token = formData.githubAuthType === 'pat' ? formData.repository.token : undefined;
        // Wizard only creates repositories, so there is never an existing key to remove.
        const signingKeySecret = deriveSigningKeySecret(formData.repository, false);

        const rsp = await submitData(spec, {
          token: token ? { create: token } : undefined,
          commitSigningKey: signingKeySecret,
        });
        if (rsp.error) {
          if (isFetchError(rsp.error)) {
            setStepStatusInfo({
              status: 'error',
              error: {
                title: repositoryRequestFailed,
                message: rsp.error.data.message,
              },
            });
          } else {
            setStepStatusInfo({
              status: 'error',
              error: repositoryRequestFailed,
            });
          }
          return;
        }

        const savedGitUrl = rsp.data?.spec?.git?.url;
        if (savedGitUrl && savedGitUrl !== formData.repository.url) {
          setValue('repository.url', savedGitUrl);
        }

        const name = rsp.data?.metadata?.name;
        if (name) {
          setValue('repositoryName', name);
          setStepStatusInfo({ status: 'success' });
          onSuccess();
        } else {
          setStepStatusInfo({
            status: 'error',
            error: {
              title: repositoryRequestFailed,
              message: t(
                'provisioning.provisioning-wizard.on-submit.error.no-repository-name',
                'Repository was saved but no name was returned'
              ),
            },
          });
        }
      } catch (error) {
        if (isFetchError(error)) {
          const errors = getFormErrors(error.data);
          const extractedErrors = extractFormErrors(error.data);
          const extractedMessage = extractedErrors
            .map((error) => error.detail)
            .filter((detail): detail is string => Boolean(detail));
          // Check for special case: token error when using GitHub App
          const tokenError = errors.find(([field]) => field === 'repository.token');
          if (tokenError && activeStep === 'connection' && formData.githubAuthType !== 'pat') {
            const [, errorMessage] = tokenError;
            setStepStatusInfo({
              status: 'error',
              error: {
                title: repositoryConnectionFailed,
                message: errorMessage.message,
              },
            });
          } else if (errors.length > 0) {
            const visibleFields = currentStepConfig?.formFields;
            for (const [field, errorMessage] of errors) {
              if (!visibleFields || visibleFields.includes(field)) {
                setError(field, errorMessage);
              }
            }

            const combinedMessage = errors.map(([, err]) => err.message).join('\n');
            setStepStatusInfo({
              status: 'error',
              error: {
                title: repositoryConnectionFailed,
                message: combinedMessage,
              },
            });
          } else {
            setStepStatusInfo({
              status: 'error',
              error: {
                title: repositoryConnectionFailed,
                message: extractedMessage || error.data.message,
              },
            });
          }
        } else {
          setStepStatusInfo({
            status: 'error',
            error: repositoryConnectionFailed,
          });
        }
      } finally {
        setIsSubmitting(false);
      }
    } else {
      if (activeStep === 'authType') {
        const formData = getValues();
        if (formData.githubAuthType) {
          onSuccess();
        }
        return;
      }

      onSuccess();
    }
  }, [
    activeStep,
    currentStepConfig,
    methods,
    submitData,
    setStepStatusInfo,
    onSuccess,
    repositoryRequestFailed,
    repositoryConnectionFailed,
    setValue,
    fetchConnection,
  ]);

  return {
    isSubmitting,
    handleSubmit,
  };
}
