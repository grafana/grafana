import { EditorView } from '@codemirror/view';
import { type ReactNode } from 'react';
import { FormProvider, useForm } from 'react-hook-form';
import { type Props } from 'react-virtualized-auto-sizer';
import { render, screen, userEvent } from 'test/test-utils';

import { setupMswServer } from 'app/features/alerting/unified/mockApi';
import { grantUserPermissions } from 'app/features/alerting/unified/mocks';
import { getAlertmanagerConfig } from 'app/features/alerting/unified/mocks/server/entities/alertmanagers';
import {
  addTemplateToDb,
  resetTemplatesDb,
} from 'app/features/alerting/unified/mocks/server/handlers/k8s/templates.k8s';
import { AlertmanagerProvider } from 'app/features/alerting/unified/state/AlertmanagerContext';
import { type NotificationChannelOption } from 'app/features/alerting/unified/types/alerting';
import { KnownProvenance } from 'app/features/alerting/unified/types/knownProvenance';
import { GRAFANA_RULES_SOURCE_NAME } from 'app/features/alerting/unified/utils/constants';
import { DEFAULT_TEMPLATES } from 'app/features/alerting/unified/utils/template-constants';
import { AccessControlAction } from 'app/types/accessControl';

import { TemplateSelector, TemplatesPicker, WrapWithTemplateSelection, getTemplateOptions } from './TemplateSelector';
import { parseTemplates } from './utils';

const alertmanagerConfigMock = getAlertmanagerConfig(GRAFANA_RULES_SOURCE_NAME);

jest.mock(
  'react-virtualized-auto-sizer',
  () =>
    ({ children }: Props) =>
      children({ width: 600, height: 400, scaledWidth: 1, scaledHeight: 1 })
);

const renderWithProvider = (children: ReactNode) =>
  render(
    <AlertmanagerProvider accessType="notification" alertmanagerSourceName={GRAFANA_RULES_SOURCE_NAME}>
      {children}
    </AlertmanagerProvider>
  );

setupMswServer();
describe('getTemplateOptions function', () => {
  it('should return the last template when there are duplicates', () => {
    const rawTemplates = {
      file1:
        '{{ define "template1" }}{{ len .Alerts.Firing }} firing alert(s), {{ len .Alerts.Resolved }} resolved alert(s){{ end }}',
      // duplicated define, the last one should be returned
      file2:
        '{{ define "template1" }}{{ len .Alerts.Firing }} firing alert(s), {{ len .Alerts.Resolved }} resolved alert(s) this is the last one{{ end }}',
      file3:
        '{{ define "email.subject" }}{{ len .Alerts.Firing }} firing alert(s), {{ len .Alerts.Resolved }} resolved alert(s){{ end }}',
      // define with a minus sign
      file4: '{{ define "template_with_minus" -}}{{ .Annotations.summary }}{{- end }}',
      file5: '',
      //nested templates
      file6: `{{ define "nested" }}
      Main Template Content
      {{ template "sub1" }}
      {{ template "sub2" }}
      {{ end }}

      {{ define "sub1" }}
      Sub Template 1 Content
      {{ end }}

      {{ define "sub2" }}
      Sub Template 2 Content
      {{ end }}`,
    };

    const templateFiles = Object.entries(rawTemplates).map(([title, content]) => {
      return {
        uid: title,
        title,
        content,
        provenance: KnownProvenance.None,
        kind: 'grafana' as const,
      };
    });
    const defaultTemplates = parseTemplates(DEFAULT_TEMPLATES);
    const result = getTemplateOptions(templateFiles, defaultTemplates);

    const template1Matches = result.filter((option) => option.label === 'template1');
    expect(template1Matches).toHaveLength(1);
    expect(template1Matches[0].value?.content).toMatch(/this is the last one/i);

    const file5Matches = result.filter((option) => option.label === 'file5');
    expect(file5Matches).toHaveLength(0);

    expect(result).toMatchSnapshot();
  });

  it('processes templates with kind field correctly', () => {
    const templateFiles = [
      {
        uid: 'grafana-template',
        title: 'grafana-template',
        content: '{{ define "grafana-template" }} Grafana content {{ end }}',
        provenance: KnownProvenance.None,
        kind: 'grafana' as const,
      },
      {
        uid: 'mimir-template',
        title: 'mimir-template',
        content: '{{ define "mimir-template" }} Mimir content {{ end }}',
        provenance: KnownProvenance.None,
        kind: 'mimir' as const,
      },
    ];

    const defaultTemplates = parseTemplates(DEFAULT_TEMPLATES);
    const result = getTemplateOptions(templateFiles, defaultTemplates);

    const grafanaMatch = result.find((option) => option.label === 'grafana-template');
    const mimirMatch = result.find((option) => option.label === 'mimir-template');

    expect(grafanaMatch).toBeDefined();
    expect(mimirMatch).toBeDefined();
  });

  it('prefers a user definition over a built-in default with the same name', () => {
    const templateFiles = [
      {
        uid: 'override',
        title: 'override',
        content: '{{ define "default.message" }}My own message{{ end }}',
        provenance: KnownProvenance.None,
        kind: 'grafana' as const,
      },
    ];

    const result = getTemplateOptions(templateFiles, parseTemplates(DEFAULT_TEMPLATES));

    const matches = result.filter((option) => option.label === 'default.message');
    expect(matches).toHaveLength(1);
    expect(matches[0].value?.content).toMatch(/My own message/);
  });
});

describe('TemplatesPicker', () => {
  beforeEach(() => {
    grantUserPermissions([
      AccessControlAction.AlertingNotificationsRead,
      AccessControlAction.AlertingNotificationsExternalRead,
    ]);
    // Reset templates to default state before each test
    resetTemplatesDb();
  });

  it('allows selection of templates', async () => {
    const onSelect = jest.fn();
    const mockOption = { label: 'title' } as NotificationChannelOption;
    const { user } = renderWithProvider(<TemplatesPicker onSelect={onSelect} option={mockOption} valueInForm="" />);
    await user.click(await screen.findByText(/edit title/i));
    const input = await screen.findByRole('combobox');
    expect(screen.queryByText('slack-template')).not.toBeInTheDocument();
    await user.click(input);
    expect(screen.getAllByRole('option')).toHaveLength(Object.keys(alertmanagerConfigMock.template_files).length + 3); // 4 templates in mock plus 3 in the default template
    const template = screen.getByRole('option', { name: 'slack-template' });
    await user.click(template);
    const editor = await screen.findByRole('textbox', { name: 'Template content' });
    expect(editor).toHaveTextContent('{{ define "slack-template" }} Custom slack template {{ end }}');
    expect(EditorView.findFromDOM(editor)?.state.readOnly).toBe(true);
    // eslint-disable-next-line testing-library/no-node-access
    expect(editor.closest('.cm-editor')).toHaveStyle({ height: '400px' });

    await user.click(input);
    await user.click(screen.getByRole('option', { name: 'custom-email' }));
    expect(editor).toHaveTextContent('Custom email template');
  });

  it('filters out Mimir templates when filterKind is grafana', async () => {
    addTemplateToDb('mimir-template', '{{ define "mimir-template" }} Mimir template content {{ end }}', 'mimir');

    const onSelect = jest.fn();
    const mockOption = { label: 'title' } as NotificationChannelOption;

    const { user } = renderWithProvider(<TemplatesPicker onSelect={onSelect} option={mockOption} valueInForm="" />);

    await user.click(await screen.findByText(/edit title/i));

    const input = await screen.findByRole('combobox');
    await userEvent.click(input);

    expect(screen.queryByRole('option', { name: 'mimir-template' })).not.toBeInTheDocument();
    expect(screen.getByRole('option', { name: 'slack-template' })).toBeInTheDocument();
  });

  it('shows the user definition when a template redefines a built-in default', async () => {
    addTemplateToDb('override', '{{ define "default.message" }}My own message{{ end }}', 'grafana');

    const mockOption = { label: 'title' } as NotificationChannelOption;
    const { user } = renderWithProvider(<TemplatesPicker onSelect={jest.fn()} option={mockOption} valueInForm="" />);

    await user.click(await screen.findByText(/edit title/i));
    await user.click(await screen.findByRole('combobox'));
    await user.click(screen.getByRole('option', { name: 'default.message' }));

    expect(await screen.findByRole('textbox', { name: 'Template content' })).toHaveTextContent('My own message');
  });

  it('disables Save until a template is selected', async () => {
    const onSelect = jest.fn();
    const mockOption = { label: 'title' } as NotificationChannelOption;
    const { user } = renderWithProvider(<TemplatesPicker onSelect={onSelect} option={mockOption} valueInForm="" />);

    await user.click(await screen.findByText(/edit title/i));
    await user.click(await screen.findByRole('combobox'));
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();

    await user.click(screen.getByRole('option', { name: 'slack-template' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));

    expect(onSelect).toHaveBeenCalledWith('{{ template "slack-template" . }}');
  });

  it('keeps Save enabled when the field already references a listed template', async () => {
    const mockOption = { label: 'title' } as NotificationChannelOption;
    const { user } = renderWithProvider(
      <TemplatesPicker onSelect={jest.fn()} option={mockOption} valueInForm='{{ template "slack-template" . }}' />
    );

    await user.click(await screen.findByText(/edit title/i));

    expect(await screen.findByRole('button', { name: 'Save' })).toBeEnabled();
  });

  it('keeps Save enabled on the custom tab', async () => {
    const mockOption = { label: 'title' } as NotificationChannelOption;
    const { user } = renderWithProvider(<TemplatesPicker onSelect={jest.fn()} option={mockOption} valueInForm="" />);

    await user.click(await screen.findByText(/edit title/i));
    await user.click(await screen.findByRole('radio', { name: /enter custom title/i }));

    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
  });

  it('shows all templates when filterKind is not specified', async () => {
    addTemplateToDb('mimir-template', '{{ define "mimir-template" }} Mimir template content {{ end }}', 'mimir');

    const onSelect = jest.fn();
    const mockOption = { label: 'title' } as NotificationChannelOption;

    // Render TemplateSelector directly without the TemplatesPicker wrapper
    // to test the filterKind prop behavior in isolation
    renderWithProvider(<TemplateSelector onSelect={onSelect} onClose={jest.fn()} option={mockOption} valueInForm="" />);

    const input = await screen.findByRole('combobox');
    await userEvent.click(input);

    expect(screen.getByRole('option', { name: 'slack-template' })).toBeInTheDocument();
    expect(screen.getByRole('option', { name: 'mimir-template' })).toBeInTheDocument();
  });
});

describe('WrapWithTemplateSelection', () => {
  const FormWrapper = ({
    children,
    defaultValues,
  }: {
    children: React.ReactNode;
    defaultValues?: Record<string, unknown>;
  }) => {
    const methods = useForm({ defaultValues });
    return (
      <AlertmanagerProvider accessType="notification" alertmanagerSourceName={GRAFANA_RULES_SOURCE_NAME}>
        <FormProvider {...methods}>{children}</FormProvider>
      </AlertmanagerProvider>
    );
  };

  const templateOption = {
    label: 'Title',
    placeholder: '{{ template "default.title" . }}',
  } as NotificationChannelOption;

  it('should show Edit button when readOnly is false and field has a template value', () => {
    render(
      <FormWrapper defaultValues={{ title: '{{ template "default.title" . }}' }}>
        <WrapWithTemplateSelection
          useTemplates={true}
          onSelectTemplate={jest.fn()}
          option={templateOption}
          name="title"
          readOnly={false}
        >
          <input />
        </WrapWithTemplateSelection>
      </FormWrapper>
    );

    expect(screen.getByRole('button', { name: /edit title/i })).toBeInTheDocument();
  });

  it('should NOT show Edit button when readOnly is true and field has a template value', () => {
    render(
      <FormWrapper defaultValues={{ title: '{{ template "default.title" . }}' }}>
        <WrapWithTemplateSelection
          useTemplates={true}
          onSelectTemplate={jest.fn()}
          option={templateOption}
          name="title"
          readOnly={true}
        >
          <input />
        </WrapWithTemplateSelection>
      </FormWrapper>
    );

    expect(screen.queryByRole('button', { name: /edit title/i })).not.toBeInTheDocument();
    expect(screen.getByText(/Template: default\.title/)).toBeInTheDocument();
  });

  it('should NOT show Edit button when readOnly is true and field is empty', () => {
    render(
      <FormWrapper defaultValues={{ title: '' }}>
        <WrapWithTemplateSelection
          useTemplates={true}
          onSelectTemplate={jest.fn()}
          option={templateOption}
          name="title"
          readOnly={true}
        >
          <input />
        </WrapWithTemplateSelection>
      </FormWrapper>
    );

    expect(screen.queryByRole('button', { name: /edit title/i })).not.toBeInTheDocument();
  });
});
