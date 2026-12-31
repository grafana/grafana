import userEvent from '@testing-library/user-event';
import { type DeepMap, type FieldError, type FieldValues, FormProvider, useForm } from 'react-hook-form';
import { render, screen, waitFor } from 'test/test-utils';

import {
  type NotificationChannelOption,
  type NotificationChannelSecureFields,
  type OptionMeta,
} from 'app/features/alerting/unified/types/alerting';

import { OptionField } from './OptionField';

const TestWrapper = ({ children }: { children: React.ReactNode }) => {
  const methods = useForm();
  return <FormProvider {...methods}>{children}</FormProvider>;
};

const renderOptionField = (
  option: NotificationChannelOption,
  props: {
    getOptionMeta?: (option: NotificationChannelOption) => OptionMeta;
    readOnly?: boolean;
    secureFields?: NotificationChannelSecureFields;
    secureFieldPathPrefix?: string;
    onResetSecureField?: (propertyName: string) => void;
    error?: FieldError | DeepMap<FieldValues, FieldError>;
    defaultValue?: unknown;
  } = {}
) => {
  const defaultProps = {
    option,
    defaultValue: '',
    pathPrefix: 'test.',
    secureFields: {},
    ...props,
  };

  return render(
    <TestWrapper>
      <OptionField {...defaultProps} />
    </TestWrapper>
  );
};

describe('OptionField', () => {
  describe('Protected field indicator', () => {
    it('should display lock icon with tooltip when field is protected and readOnly', async () => {
      const option: NotificationChannelOption = {
        propertyName: 'testField',
        label: 'Test Field',
        description: 'A test field',
        element: 'input',
        inputType: 'text',
        placeholder: '',
        required: false,
        secure: false,
        showWhen: { field: '', is: '' },
        validationRule: '',
        protected: true,
        dependsOn: '',
      };

      const getOptionMeta = jest.fn().mockReturnValue({ readOnly: true, required: false });

      renderOptionField(option, { getOptionMeta });

      // Check that lock icon is displayed
      const lockIcon = screen.getByTestId('lock-icon');
      expect(lockIcon).toBeInTheDocument();

      // Hover over the icon to show tooltip
      await userEvent.hover(lockIcon);

      // Check that tooltip appears with correct text
      await waitFor(() => {
        expect(
          screen.getByText('This field is protected and can only be edited by users with elevated permissions')
        ).toBeInTheDocument();
      });
    });

    it('should NOT display lock icon when field is protected but NOT readOnly', () => {
      const option: NotificationChannelOption = {
        propertyName: 'testField',
        label: 'Test Field',
        description: 'A test field',
        element: 'input',
        inputType: 'text',
        placeholder: '',
        required: false,
        secure: false,
        showWhen: { field: '', is: '' },
        validationRule: '',
        protected: true,
        dependsOn: '',
      };

      const getOptionMeta = jest.fn().mockReturnValue({ readOnly: false, required: false });

      renderOptionField(option, { getOptionMeta });

      // Lock icon should not be displayed
      expect(screen.queryByTestId('lock-icon')).not.toBeInTheDocument();
    });

    it('should NOT display lock icon when field is NOT protected', () => {
      const option: NotificationChannelOption = {
        propertyName: 'testField',
        label: 'Test Field',
        description: 'A test field',
        element: 'input',
        inputType: 'text',
        placeholder: '',
        required: false,
        secure: false,
        showWhen: { field: '', is: '' },
        validationRule: '',
        protected: false,
        dependsOn: '',
      };

      const getOptionMeta = jest.fn().mockReturnValue({ readOnly: true, required: false });

      renderOptionField(option, { getOptionMeta });

      // Lock icon should not be displayed
      expect(screen.queryByTestId('lock-icon')).not.toBeInTheDocument();
    });

    it('should NOT display lock icon when getOptionMeta is not provided', () => {
      const option: NotificationChannelOption = {
        propertyName: 'testField',
        label: 'Test Field',
        description: 'A test field',
        element: 'input',
        inputType: 'text',
        placeholder: '',
        required: false,
        secure: false,
        showWhen: { field: '', is: '' },
        validationRule: '',
        protected: true,
        dependsOn: '',
      };

      renderOptionField(option);

      // Lock icon should not be displayed
      expect(screen.queryByTestId('lock-icon')).not.toBeInTheDocument();
    });

    it('should display lock icon for checkbox fields when protected and readOnly', () => {
      const option: NotificationChannelOption = {
        propertyName: 'testCheckbox',
        label: 'Test Checkbox',
        description: 'A test checkbox',
        element: 'checkbox',
        inputType: '',
        placeholder: '',
        required: false,
        secure: false,
        showWhen: { field: '', is: '' },
        validationRule: '',
        protected: true,
        dependsOn: '',
      };

      const getOptionMeta = jest.fn().mockReturnValue({ readOnly: true, required: false });

      renderOptionField(option, { getOptionMeta });

      // Lock icon should be displayed even for checkbox
      const lockIcon = screen.getByTestId('lock-icon');
      expect(lockIcon).toBeInTheDocument();
    });

    it('should display lock icon for select fields when protected and readOnly', () => {
      const option: NotificationChannelOption = {
        propertyName: 'testSelect',
        label: 'Test Select',
        description: 'A test select',
        element: 'select',
        inputType: '',
        placeholder: '',
        required: false,
        secure: false,
        showWhen: { field: '', is: '' },
        validationRule: '',
        protected: true,
        dependsOn: '',
        selectOptions: [
          { label: 'Option 1', value: 'opt1' },
          { label: 'Option 2', value: 'opt2' },
        ],
      };

      const getOptionMeta = jest.fn().mockReturnValue({ readOnly: true, required: false });

      renderOptionField(option, { getOptionMeta });

      // Lock icon should be displayed
      const lockIcon = screen.getByTestId('lock-icon');
      expect(lockIcon).toBeInTheDocument();
    });
  });

  describe('Read-only encrypted fields', () => {
    const secureInputOption: NotificationChannelOption = {
      propertyName: 'apiKey',
      label: 'API Key',
      description: 'Secret API key',
      element: 'input',
      inputType: 'text',
      placeholder: '',
      required: false,
      secure: true,
      secureFieldKey: 'apiKey',
      showWhen: { field: '', is: '' },
      validationRule: '',
      protected: false,
      dependsOn: '',
    };

    const secureTextareaOption: NotificationChannelOption = {
      propertyName: 'privateKey',
      label: 'Private Key',
      description: 'Secret private key',
      element: 'textarea',
      inputType: '',
      placeholder: '',
      required: false,
      secure: true,
      secureFieldKey: 'privateKey',
      showWhen: { field: '', is: '' },
      validationRule: '',
      protected: false,
      dependsOn: '',
    };

    it('should show Reset button for encrypted input field when NOT readOnly', () => {
      renderOptionField(secureInputOption, {
        secureFields: { apiKey: true },
      });

      expect(screen.getByRole('button', { name: 'Reset' })).toBeInTheDocument();
      expect(screen.getByDisplayValue('configured')).toBeInTheDocument();
    });

    it('should NOT show Reset button for encrypted input field when readOnly', () => {
      renderOptionField(secureInputOption, {
        readOnly: true,
        secureFields: { apiKey: true },
      });

      expect(screen.queryByRole('button', { name: 'Reset' })).not.toBeInTheDocument();
      expect(screen.getByDisplayValue('configured')).toBeInTheDocument();
    });

    it('should show Reset button for encrypted textarea field when NOT readOnly', () => {
      renderOptionField(secureTextareaOption, {
        secureFields: { privateKey: true },
      });

      expect(screen.getByRole('button', { name: 'Reset' })).toBeInTheDocument();
      expect(screen.getByDisplayValue('configured')).toBeInTheDocument();
    });

    it('should NOT show Reset button for encrypted textarea field when readOnly', () => {
      renderOptionField(secureTextareaOption, {
        readOnly: true,
        secureFields: { privateKey: true },
      });

      expect(screen.queryByRole('button', { name: 'Reset' })).not.toBeInTheDocument();
      expect(screen.getByDisplayValue('configured')).toBeInTheDocument();
    });
  });

  describe('Subform fields', () => {
    it('should pass getOptionMeta to SubformField component', () => {
      const getOptionMeta = jest.fn().mockReturnValue({ readOnly: true, required: false });

      const option: NotificationChannelOption = {
        propertyName: 'testSubform',
        label: 'Test Subform',
        description: 'A test subform',
        element: 'subform',
        inputType: '',
        placeholder: '',
        required: false,
        secure: false,
        showWhen: { field: '', is: '' },
        validationRule: '',
        protected: false,
        dependsOn: '',
        subformOptions: [
          {
            propertyName: 'nestedField',
            label: 'Nested Field',
            description: 'A nested field',
            element: 'input',
            inputType: 'text',
            placeholder: '',
            required: false,
            secure: false,
            showWhen: { field: '', is: '' },
            validationRule: '',
            protected: true,
            dependsOn: '',
          },
        ],
      };

      renderOptionField(option, { getOptionMeta, defaultValue: { nestedField: 'test' } });

      // The subform should be rendered with the nested field
      expect(screen.getByText('Test Subform')).toBeInTheDocument();

      // Verify that getOptionMeta was called for the nested field
      // This ensures it was passed through to the SubformField component
      expect(getOptionMeta).toHaveBeenCalled();
    });

    it('should display lock icon for protected fields inside subform when readOnly', async () => {
      const getOptionMeta = jest.fn((opt) => {
        // Make the nested protected field readOnly
        if (opt.protected) {
          return { readOnly: true, required: false };
        }
        return { readOnly: false, required: false };
      });

      const option: NotificationChannelOption = {
        propertyName: 'oauth2',
        label: 'OAuth2 Configuration',
        description: 'OAuth2 settings',
        element: 'subform',
        inputType: '',
        placeholder: '',
        required: false,
        secure: false,
        showWhen: { field: '', is: '' },
        validationRule: '',
        protected: false,
        dependsOn: '',
        subformOptions: [
          {
            propertyName: 'token_url',
            label: 'Token URL',
            description: 'OAuth2 token URL',
            element: 'input',
            inputType: 'text',
            placeholder: '',
            required: false,
            secure: false,
            showWhen: { field: '', is: '' },
            validationRule: '',
            protected: true,
            dependsOn: '',
          },
        ],
      };

      renderOptionField(option, { getOptionMeta, defaultValue: { token_url: 'https://example.com/token' } });

      // Check that lock icon is displayed for the nested protected field
      const lockIcon = screen.getByTestId('lock-icon');
      expect(lockIcon).toBeInTheDocument();

      // Hover over the icon to show tooltip
      await userEvent.hover(lockIcon);

      // Check that tooltip appears
      await waitFor(() => {
        expect(
          screen.getByText('This field is protected and can only be edited by users with elevated permissions')
        ).toBeInTheDocument();
      });
    });

    it('should NOT display lock icon for protected fields inside subform when user can edit', () => {
      const getOptionMeta = jest.fn().mockReturnValue({ readOnly: false, required: false });

      const option: NotificationChannelOption = {
        propertyName: 'oauth2',
        label: 'OAuth2 Configuration',
        description: 'OAuth2 settings',
        element: 'subform',
        inputType: '',
        placeholder: '',
        required: false,
        secure: false,
        showWhen: { field: '', is: '' },
        validationRule: '',
        protected: false,
        dependsOn: '',
        subformOptions: [
          {
            propertyName: 'token_url',
            label: 'Token URL',
            description: 'OAuth2 token URL',
            element: 'input',
            inputType: 'text',
            placeholder: '',
            required: false,
            secure: false,
            showWhen: { field: '', is: '' },
            validationRule: '',
            protected: true,
            dependsOn: '',
          },
        ],
      };

      renderOptionField(option, { getOptionMeta, defaultValue: { token_url: 'https://example.com/token' } });

      // Lock icon should not be displayed when user has permission
      expect(screen.queryByTestId('lock-icon')).not.toBeInTheDocument();
    });
  });

  describe('Subform array fields', () => {
    it('should pass getOptionMeta to SubformArrayField component', () => {
      const getOptionMeta = jest.fn().mockReturnValue({ readOnly: true, required: false });

      const option: NotificationChannelOption = {
        propertyName: 'testSubformArray',
        label: 'Test Subform Array',
        description: 'A test subform array',
        element: 'subform_array',
        inputType: '',
        placeholder: '',
        required: false,
        secure: false,
        showWhen: { field: '', is: '' },
        validationRule: '',
        protected: false,
        dependsOn: '',
        subformOptions: [
          {
            propertyName: 'nestedField',
            label: 'Nested Field',
            description: 'A nested field',
            element: 'input',
            inputType: 'text',
            placeholder: '',
            required: false,
            secure: false,
            showWhen: { field: '', is: '' },
            validationRule: '',
            protected: true,
            dependsOn: '',
          },
        ],
      };

      renderOptionField(option, { getOptionMeta, defaultValue: [{ nestedField: 'test' }] });

      // The subform array should be rendered
      expect(screen.getByText('Test Subform Array (1)')).toBeInTheDocument();

      // Verify that getOptionMeta was called
      expect(getOptionMeta).toHaveBeenCalled();
    });

    it('should display lock icon for protected fields inside subform array when readOnly', async () => {
      const getOptionMeta = jest.fn((opt) => {
        if (opt.protected) {
          return { readOnly: true, required: false };
        }
        return { readOnly: false, required: false };
      });

      const option: NotificationChannelOption = {
        propertyName: 'headers',
        label: 'HTTP Headers',
        description: 'Custom headers',
        element: 'subform_array',
        inputType: '',
        placeholder: '',
        required: false,
        secure: false,
        showWhen: { field: '', is: '' },
        validationRule: '',
        protected: false,
        dependsOn: '',
        subformOptions: [
          {
            propertyName: 'authorization',
            label: 'Authorization Header',
            description: 'Auth header value',
            element: 'input',
            inputType: 'text',
            placeholder: '',
            required: false,
            secure: false,
            showWhen: { field: '', is: '' },
            validationRule: '',
            protected: true,
            dependsOn: '',
          },
        ],
      };

      renderOptionField(option, { getOptionMeta, defaultValue: [{ authorization: 'Bearer token' }] });

      // Check that lock icon is displayed for the nested protected field
      const lockIcon = screen.getByTestId('lock-icon');
      expect(lockIcon).toBeInTheDocument();

      // Hover over the icon to show tooltip
      await userEvent.hover(lockIcon);

      // Check that tooltip appears
      await waitFor(() => {
        expect(
          screen.getByText('This field is protected and can only be edited by users with elevated permissions')
        ).toBeInTheDocument();
      });
    });
  });

  describe('Key value object map fields', () => {
    const option: NotificationChannelOption = {
      propertyName: 'http_headers',
      label: 'HTTP headers',
      description: 'Headers to send with the request',
      element: 'key_value_object_map',
      inputType: '',
      placeholder: '',
      required: false,
      secure: false,
      showWhen: { field: '', is: '' },
      validationRule: '',
      dependsOn: '',
      subformOptions: [
        {
          propertyName: 'values',
          label: 'Values',
          description: '',
          element: 'string_array',
          inputType: '',
          placeholder: '',
          required: false,
          secure: false,
          showWhen: { field: '', is: '' },
          validationRule: '',
          dependsOn: '',
        },
        {
          propertyName: 'secrets',
          label: 'Secrets',
          description: '',
          element: 'string_array',
          inputType: '',
          placeholder: '',
          required: false,
          secure: true,
          showWhen: { field: '', is: '' },
          validationRule: '',
          dependsOn: '',
        },
      ],
    };

    it('renders values and masks configured secure fields for each map key', () => {
      renderOptionField(option, {
        defaultValue: { 'X-Request.Trace': { values: ['trace-id'], secrets: [] } },
        secureFieldPathPrefix: 'http_config.',
        secureFields: { 'http_config.http_headers.X-Request%2ETrace.secrets': true },
      });

      expect(screen.getByDisplayValue('X-Request.Trace')).toBeInTheDocument();
      expect(screen.getByDisplayValue('trace-id')).toBeInTheDocument();
      expect(screen.getByDisplayValue('configured')).toBeInTheDocument();
    });

    it('renders unconfigured secure values as password inputs', () => {
      renderOptionField(option, {
        defaultValue: { Authorization: { values: [], secrets: ['new-secret'] } },
        secureFieldPathPrefix: 'http_config.',
      });

      expect(screen.getByDisplayValue('new-secret')).toHaveAttribute('type', 'password');
    });

    it('shows validation errors for nested map fields', () => {
      const error = {
        Authorization: {
          secrets: { type: 'required', message: 'A secret is required' },
        },
      } satisfies DeepMap<FieldValues, FieldError>;

      renderOptionField(option, {
        defaultValue: { Authorization: { values: [], secrets: [] } },
        error,
      });

      expect(screen.getByText('A secret is required')).toBeInTheDocument();
    });

    it('clears nested secure flags when a map entry is deleted', async () => {
      const user = userEvent.setup();
      const onResetSecureField = jest.fn();
      renderOptionField(option, {
        defaultValue: { 'X-Request.Trace': { values: [], secrets: [] } },
        secureFieldPathPrefix: 'http_config.',
        secureFields: { 'http_config.http_headers.X-Request%2ETrace.secrets': true },
        onResetSecureField,
      });

      await user.click(screen.getAllByRole('button', { name: 'Delete' })[0]);

      expect(onResetSecureField).toHaveBeenCalledWith('http_config.http_headers.X-Request%2ETrace.secrets');
      expect(screen.queryByDisplayValue('X-Request.Trace')).not.toBeInTheDocument();
    });

    it('adds a map entry with its schema-defined fields', async () => {
      const user = userEvent.setup();
      renderOptionField(option, { defaultValue: {} });

      await user.type(screen.getByRole('textbox', { name: 'New name' }), 'X-Request-ID');
      await user.click(screen.getByRole('button', { name: 'Add' }));

      expect(screen.getByDisplayValue('X-Request-ID')).toBeInTheDocument();
      expect(screen.getByText('Values')).toBeInTheDocument();
      expect(screen.getByText('Secrets')).toBeInTheDocument();
    });

    it('preserves an existing dotted header and its configured secret when saving and reopening the form', async () => {
      const user = userEvent.setup();
      const onSubmit = jest.fn();
      const onResetSecureField = jest.fn();
      const secureFields = { 'http_config.http_headers.X%2ERequest%2ETrace.secrets': true };
      const defaultValues = {
        test: {
          http_headers: {
            'X.Request.Trace': { values: ['before'], secrets: [] },
          },
        },
      };

      function TestForm({ initialValues = defaultValues }: { initialValues?: typeof defaultValues }) {
        const methods = useForm({ defaultValues: initialValues });
        return (
          <FormProvider {...methods}>
            <form onSubmit={methods.handleSubmit(onSubmit)}>
              <OptionField
                option={option}
                defaultValue={initialValues.test.http_headers}
                pathPrefix="test."
                secureFieldPathPrefix="http_config."
                secureFields={secureFields}
                onResetSecureField={onResetSecureField}
              />
              <button type="submit">Save</button>
            </form>
          </FormProvider>
        );
      }

      const { unmount } = render(<TestForm />);

      const valueInput = screen.getByDisplayValue('before');
      expect(screen.getByDisplayValue('configured')).toBeInTheDocument();
      await user.clear(valueInput);
      await user.type(valueInput, 'after');
      await user.click(screen.getByRole('button', { name: 'Save' }));

      await waitFor(() => expect(onSubmit).toHaveBeenCalled());
      expect(onSubmit.mock.calls[0][0]).toEqual({
        test: {
          http_headers: {
            'X.Request.Trace': { values: ['after'], secrets: [] },
          },
        },
      });

      const savedValues = JSON.parse(JSON.stringify(onSubmit.mock.calls[0][0]));
      unmount();
      render(<TestForm initialValues={savedValues} />);

      expect(screen.getByDisplayValue('X.Request.Trace')).toBeInTheDocument();
      expect(screen.getByDisplayValue('after')).toBeInTheDocument();
      expect(screen.getByDisplayValue('configured')).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: 'Save' }));

      await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(2));
      expect(onSubmit.mock.calls[1][0]).toEqual(savedValues);
      expect(onResetSecureField).not.toHaveBeenCalled();
    });
  });
});
