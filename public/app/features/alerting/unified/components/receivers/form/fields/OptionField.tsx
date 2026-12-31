import { css } from '@emotion/css';
import { type FC, useState } from 'react';
import { Controller, type DeepMap, type FieldError, type FieldValues, useFormContext } from 'react-hook-form';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { Trans, t } from '@grafana/i18n';
import {
  Button,
  Checkbox,
  Field,
  Icon,
  Input,
  RadioButtonList,
  SecretInput,
  SecretTextArea,
  Select,
  Stack,
  TextArea,
  Tooltip,
  useStyles2,
} from '@grafana/ui';
import { useControlledFieldArray } from 'app/features/alerting/unified/hooks/useControlledFieldArray';
import {
  type NotificationChannelOption,
  type NotificationChannelSecureFields,
  type OptionMeta,
} from 'app/features/alerting/unified/types/alerting';

import { ActionIcon } from '../../../rules/ActionIcon';
import { CollapsibleSection } from '../CollapsibleSection';

import { KeyValueMapInput } from './KeyValueMapInput';
import { KeyValueObjectMapInput } from './KeyValueObjectMapInput';
import { StringArrayInput } from './StringArrayInput';
import { WrapWithTemplateSelection } from './TemplateSelector';
import { getReceiverFormFieldStyles } from './styles';

interface Props {
  defaultValue: unknown;
  option: NotificationChannelOption;
  getOptionMeta?: (option: NotificationChannelOption) => OptionMeta;
  invalid?: boolean;
  pathPrefix: string;
  secureFieldPathPrefix?: string;
  error?: FieldError | DeepMap<FieldValues, FieldError> | Array<DeepMap<FieldValues, FieldError>>;
  readOnly?: boolean;
  customValidator?: (value: string) => boolean | string | Promise<boolean | string>;
  onResetSecureField?: (propertyName: string) => void;
  onDeleteSubform?: (settingsPath: string, option: NotificationChannelOption) => void;
  secureFields: NotificationChannelSecureFields;
}

export const OptionField: FC<Props> = ({
  option,
  invalid,
  pathPrefix,
  secureFieldPathPrefix = '',
  error,
  defaultValue,
  readOnly = false,
  customValidator,
  onResetSecureField,
  secureFields,
  onDeleteSubform,
  getOptionMeta,
}) => {
  if (option.element === 'subform') {
    return (
      <SubformField
        secureFields={secureFields}
        onResetSecureField={onResetSecureField}
        readOnly={readOnly}
        defaultValue={defaultValue}
        option={option}
        errors={error}
        pathPrefix={pathPrefix}
        secureFieldPathPrefix={secureFieldPathPrefix}
        onDelete={onDeleteSubform}
        getOptionMeta={getOptionMeta}
      />
    );
  }
  if (option.element === 'subform_array') {
    return (
      <SubformArrayField
        secureFields={secureFields}
        readOnly={readOnly}
        defaultValues={Array.isArray(defaultValue) ? defaultValue : undefined}
        option={option}
        pathPrefix={pathPrefix}
        secureFieldPathPrefix={secureFieldPathPrefix}
        errors={isErrorArray(error) ? error : undefined}
        getOptionMeta={getOptionMeta}
      />
    );
  }

  const shouldShowProtectedIndicator = option.protected && getOptionMeta?.(option).readOnly;

  const labelText = option.element !== 'checkbox' && option.element !== 'radio' ? option.label : undefined;

  const label = shouldShowProtectedIndicator ? <ProtectedFieldLabel label={labelText} /> : labelText;

  return (
    <Field
      label={label}
      description={option.description || undefined}
      invalid={!!error}
      error={getErrorMessage(error)}
      data-testid={selectors.pages.Alerting.ContactPointForm.settingsField(`${pathPrefix}${option.propertyName}`)}
    >
      <OptionInput
        id={`${pathPrefix}${option.propertyName}`}
        defaultValue={defaultValue}
        error={error}
        option={option}
        invalid={invalid}
        pathPrefix={pathPrefix}
        secureFieldPathPrefix={secureFieldPathPrefix}
        readOnly={readOnly}
        customValidator={customValidator}
        onResetSecureField={onResetSecureField}
        onDeleteSubform={onDeleteSubform}
        secureFields={secureFields}
        getOptionMeta={getOptionMeta}
      />
    </Field>
  );
};

export interface ConfiguredSecureFieldProps {
  id: string;
  readOnly: boolean;
  onReset: () => void;
}

export function ProtectedFieldLabel({ label }: { label?: string }) {
  return (
    <Stack direction="row" alignItems="center" gap={0.5}>
      <Tooltip
        content={t(
          'alerting.receivers.protected.field.description',
          'This field is protected and can only be edited by users with elevated permissions',
        )}
      >
        <Icon size="sm" name="lock" data-testid="lock-icon" />
      </Tooltip>
      {label}
    </Stack>
  );
}

export function ConfiguredSecretInput({ id, readOnly, onReset }: ConfiguredSecureFieldProps) {
  if (readOnly) {
    return <Input id={id} disabled={true} value="configured" />;
  }
  return <SecretInput id={id} onReset={onReset} isConfigured />;
}

function ConfiguredSecretTextArea({ id, readOnly, onReset }: ConfiguredSecureFieldProps) {
  if (readOnly) {
    return <TextArea id={id} disabled={true} value="configured" />;
  }
  return <SecretTextArea id={id} onReset={onReset} isConfigured />;
}

const OptionInput: FC<Props & { id: string }> = ({
  option,
  invalid,
  id,
  defaultValue,
  error,
  pathPrefix = '',
  secureFieldPathPrefix = '',
  readOnly = false,
  customValidator,
  onResetSecureField,
  onDeleteSubform,
  secureFields = {},
  getOptionMeta,
}) => {
  const styles = useStyles2(getStyles);
  const { control, register, setValue } = useFormContext();

  const optionMeta = getOptionMeta?.(option);

  const name = `${pathPrefix}${option.propertyName}`;

  const secureFieldKey = option.secure
    ? (option.secureFieldKey ?? `${secureFieldPathPrefix}${option.propertyName}`)
    : '';
  const isSecureFieldConfigured = secureFieldKey && secureFields?.[secureFieldKey];

  const useTemplates = option.placeholder.includes('{{ template');

  function onSelectTemplate(template: string) {
    setValue(name, template);
  }

  switch (option.element) {
    case 'checkbox':
      return (
        <Checkbox
          id={id}
          readOnly={readOnly}
          disabled={readOnly}
          className={styles.checkbox}
          {...register(name)}
          label={option.label}
          description={option.description}
        />
      );
    case 'input':
      return (
        <WrapWithTemplateSelection
          useTemplates={useTemplates}
          option={option}
          name={name}
          onSelectTemplate={onSelectTemplate}
          readOnly={readOnly}
        >
          {isSecureFieldConfigured ? (
            <ConfiguredSecretInput id={id} readOnly={readOnly} onReset={() => onResetSecureField?.(secureFieldKey)} />
          ) : (
            <Input
              id={id}
              readOnly={readOnly || useTemplates || optionMeta?.readOnly}
              invalid={invalid}
              type={option.inputType}
              {...register(name, {
                required: optionMeta?.required,
                validate: {
                  validationRule: (v) =>
                    option.validationRule ? validateOption(v, option.validationRule, option.required) : true,
                  customValidator: (v) => (customValidator ? customValidator(v) : true),
                },
                setValueAs: option.setValueAs,
              })}
              placeholder={option.placeholder}
            />
          )}
        </WrapWithTemplateSelection>
      );

    case 'select':
      return (
        <Controller
          render={({ field: { onChange, ref, ...field } }) => (
            <Select
              disabled={readOnly}
              options={option.selectOptions ?? undefined}
              invalid={invalid}
              onChange={(value) => onChange(value.value)}
              {...field}
            />
          )}
          control={control}
          name={name}
          defaultValue={option.defaultValue?.value}
          rules={{
            validate: {
              customValidator: (v) => (customValidator ? customValidator(v) : true),
            },
          }}
        />
      );
    case 'radio':
      return (
        <>
          <legend className={styles.legend}>{option.label}</legend>
          <Controller
            render={({ field: { ref, ...field } }) => (
              <RadioButtonList disabled={readOnly} options={option.selectOptions ?? []} {...field} />
            )}
            control={control}
            defaultValue={option.defaultValue?.value}
            name={name}
            rules={{
              required: option.required ? 'Option is required' : false,
              validate: {
                validationRule: (v) =>
                  option.validationRule ? validateOption(v, option.validationRule, option.required) : true,
                customValidator: (v) => (customValidator ? customValidator(v) : true),
              },
            }}
          />
        </>
      );
    case 'textarea':
      return (
        <WrapWithTemplateSelection
          useTemplates={useTemplates}
          option={option}
          name={name}
          onSelectTemplate={onSelectTemplate}
          readOnly={readOnly}
        >
          {isSecureFieldConfigured ? (
            <ConfiguredSecretTextArea
              id={id}
              readOnly={readOnly}
              onReset={() => onResetSecureField?.(secureFieldKey)}
            />
          ) : (
            <TextArea
              id={id}
              readOnly={readOnly || useTemplates}
              invalid={invalid}
              placeholder={option.placeholder}
              {...register(name, {
                required: option.required ? 'Required' : false,
                validate: (v) =>
                  option.validationRule !== '' ? validateOption(v, option.validationRule, option.required) : true,
              })}
            />
          )}
        </WrapWithTemplateSelection>
      );
    case 'string_array':
      return isSecureFieldConfigured ? (
        <ConfiguredSecretInput
          id={id}
          readOnly={readOnly}
          onReset={() => {
            onResetSecureField?.(secureFieldKey);
            if (option.secure) {
              setValue(name, []);
            }
          }}
        />
      ) : (
        <Controller
          render={({ field: { value, onChange } }) => (
            <StringArrayInput
              readOnly={readOnly}
              inputType={option.secure ? option.inputType || 'password' : option.inputType}
              value={value}
              onChange={onChange}
            />
          )}
          control={control}
          name={name}
          defaultValue={defaultValue ?? []}
        />
      );
    case 'key_value_map':
      return (
        <Controller
          render={({ field: { value, onChange } }) => (
            <KeyValueMapInput readOnly={readOnly} value={value} onChange={onChange} />
          )}
          control={control}
          name={name}
        />
      );

    case 'key_value_object_map':
      return (
        <Controller
          render={({ field: { value, onChange } }) => (
            <KeyValueObjectMapInput
              option={option}
              secureFieldPathPrefix={secureFieldPathPrefix}
              secureFields={secureFields}
              errors={isNestedErrors(error) ? error : undefined}
              readOnly={readOnly}
              value={value}
              onChange={onChange}
              onResetSecureField={onResetSecureField}
              getOptionMeta={getOptionMeta}
              onDeleteSubform={onDeleteSubform}
            />
          )}
          control={control}
          name={name}
          defaultValue={defaultValue ?? {}}
        />
      );

    default:
      console.error('Element not supported', option.element);
      return null;
  }
};

function isErrorArray(error: Props['error']): error is Array<DeepMap<FieldValues, FieldError>> {
  return Array.isArray(error);
}

function isNestedErrors(error: Props['error']): error is DeepMap<FieldValues, FieldError> {
  return !!error && !Array.isArray(error) && !isFieldError(error);
}

function isFieldError(error: FieldError | DeepMap<FieldValues, FieldError>): error is FieldError {
  return typeof error.type === 'string';
}

function getErrorMessage(error: Props['error']): string | undefined {
  if (error && !Array.isArray(error) && isFieldError(error)) {
    return error.message;
  }
  return undefined;
}

const getStyles = (theme: GrafanaTheme2) => ({
  checkbox: css({
    height: 'auto', // native checkbox has fixed height which does not take into account description
  }),
  legend: css({
    fontSize: theme.typography.h6.fontSize,
  }),
});

const validateOption = (value: string, validationRule: string, required: boolean) => {
  if (value === '' && !required) {
    return true;
  }

  return RegExp(validationRule).test(value) ? true : 'Invalid format';
};

interface SubformFieldProps {
  defaultValue: any;
  option: NotificationChannelOption;
  getOptionMeta?: (option: NotificationChannelOption) => OptionMeta;
  pathPrefix: string;
  secureFieldPathPrefix?: string;
  errors?: DeepMap<any, FieldError>;
  readOnly?: boolean;
  secureFields: NotificationChannelSecureFields;
  /**
   * Callback function to delete a subform field. Removal requires side effects
   * like settings and secure fields cleanup.
   */
  onDelete?: (settingsPath: string, option: NotificationChannelOption) => void;
  onResetSecureField?: (propertyName: string) => void;
}

const SubformField = ({
  option,
  pathPrefix,
  secureFieldPathPrefix = '',
  errors,
  defaultValue,
  getOptionMeta,
  readOnly = false,
  secureFields,
  onDelete,
  onResetSecureField,
}: SubformFieldProps) => {
  const styles = useStyles2(getReceiverFormFieldStyles);
  const name = `${pathPrefix}${option.propertyName}`;
  const { watch } = useFormContext();
  const _watchValue = watch(name);
  const value = _watchValue === undefined ? defaultValue : _watchValue;

  const [show, setShow] = useState(!!value);

  const onDeleteClick = () => {
    onDelete?.(name, option);
    setShow(false);
  };

  return (
    <div className={styles.wrapper} data-testid={`${name}.container`}>
      <h6>{option.label}</h6>
      {option.description && <p className={styles.description}>{option.description}</p>}
      {show && (
        <>
          {!readOnly && onDelete && (
            <ActionIcon
              data-testid={`${name}.delete-button`}
              icon="trash-alt"
              tooltip={t('alerting.subform-field.tooltip-delete', 'delete')}
              onClick={onDeleteClick}
              className={styles.deleteIcon}
            />
          )}
          {(option.subformOptions ?? []).map((subOption) => {
            return (
              <OptionField
                readOnly={readOnly}
                getOptionMeta={getOptionMeta}
                onResetSecureField={onResetSecureField}
                onDeleteSubform={onDelete}
                secureFields={secureFields}
                defaultValue={defaultValue?.[subOption.propertyName]}
                key={subOption.propertyName}
                option={subOption}
                pathPrefix={`${name}.`}
                secureFieldPathPrefix={`${secureFieldPathPrefix}${option.propertyName}.`}
                error={errors?.[subOption.propertyName]}
              />
            );
          })}
        </>
      )}
      {!show && !readOnly && (
        <Button
          className={styles.addButton}
          type="button"
          variant="secondary"
          icon="plus"
          size="sm"
          onClick={() => setShow(true)}
          data-testid={`${name}.add-button`}
        >
          <Trans i18nKey="alerting.subform-field.add">Add</Trans>
        </Button>
      )}
    </div>
  );
};

interface SubformArrayFieldProps {
  defaultValues?: any[];
  option: NotificationChannelOption;
  pathPrefix: string;
  secureFieldPathPrefix?: string;
  errors?: Array<DeepMap<any, FieldError>>;
  readOnly?: boolean;
  secureFields: NotificationChannelSecureFields;
  getOptionMeta?: (option: NotificationChannelOption) => OptionMeta;
}

const SubformArrayField = ({
  option,
  pathPrefix,
  secureFieldPathPrefix = '',
  errors,
  defaultValues,
  readOnly = false,
  secureFields,
  getOptionMeta,
}: SubformArrayFieldProps) => {
  const styles = useStyles2(getReceiverFormFieldStyles);
  const path = `${pathPrefix}${option.propertyName}`;
  const formAPI = useFormContext();
  const { fields, append, remove } = useControlledFieldArray({ name: path, formAPI, defaults: defaultValues });

  return (
    <div className={styles.wrapper}>
      <CollapsibleSection
        className={styles.collapsibleSection}
        // eslint-disable-next-line @grafana/i18n/no-untranslated-strings
        label={`${option.label} (${fields.length})`}
        description={option.description}
      >
        {(fields ?? defaultValues ?? []).map((field, itemIndex) => {
          return (
            <div key={itemIndex} className={styles.wrapper}>
              {!readOnly && (
                <ActionIcon
                  data-testid={`${path}.${itemIndex}.delete-button`}
                  icon="trash-alt"
                  tooltip={t('alerting.subform-array-field.tooltip-delete', 'delete')}
                  onClick={() => remove(itemIndex)}
                  className={styles.deleteIcon}
                />
              )}
              {option.subformOptions?.map((subOption) => (
                <OptionField
                  readOnly={readOnly}
                  getOptionMeta={getOptionMeta}
                  secureFields={secureFields}
                  defaultValue={field?.[subOption.propertyName]}
                  key={subOption.propertyName}
                  option={subOption}
                  pathPrefix={`${path}.${itemIndex}.`}
                  secureFieldPathPrefix={`${secureFieldPathPrefix}${option.propertyName}.${itemIndex}.`}
                  error={errors?.[itemIndex]?.[subOption.propertyName]}
                />
              ))}
            </div>
          );
        })}
        {!readOnly && (
          <Button
            data-testid={`${path}.add-button`}
            className={styles.addButton}
            type="button"
            variant="secondary"
            icon="plus"
            size="sm"
            onClick={() => append({ __id: String(Math.random()) })}
          >
            <Trans i18nKey="alerting.subform-array-field.add">Add</Trans>
          </Button>
        )}
      </CollapsibleSection>
    </div>
  );
};
