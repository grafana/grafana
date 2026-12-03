import { act, screen } from '@testing-library/react';
import { render, testWithFeatureToggles } from 'test/test-utils';

import { type AssistantHook, useAssistant } from '@grafana/assistant';
import { selectors } from '@grafana/e2e-selectors';

import { DashboardCard } from './DashboardCard';
import {
  createMockCustomTemplateDashboard,
  createMockGnetDashboard,
  createMockPluginDashboard,
} from './utils/test-utils';

jest.mock('@grafana/assistant', () => ({
  useAssistant: jest.fn(),
  createAssistantContextItem: jest.fn(),
}));

const useAssistantMock = jest.mocked(useAssistant);

const createMockDetails = (overrides = {}) => ({
  id: '123',
  datasource: 'Prometheus',
  dependencies: ['Prometheus'],
  publishedBy: 'Test Org',
  lastUpdate: '1 Jan 2025',
  grafanaComUrl: 'https://grafana.com/grafana/dashboards/123-test/',
  ...overrides,
});

describe('DashboardCard', () => {
  const mockOnClick = jest.fn();
  const mockOpenAssistant = jest.fn();

  beforeEach(() => {
    jest.clearAllMocks();
    // Default: assistant not available
    useAssistantMock.mockReturnValue({
      isLoading: false,
      isAvailable: false,
      openAssistant: mockOpenAssistant,
    } as unknown as AssistantHook);
  });

  it('should render title as heading', () => {
    const dashboard = createMockPluginDashboard();
    render(
      <DashboardCard title="My Dashboard" dashboard={dashboard} onClick={mockOnClick} kind="suggested_dashboard" />
    );

    expect(screen.getByRole('heading', { name: 'My Dashboard' })).toBeInTheDocument();
  });

  it('should render image when imageUrl is provided', () => {
    const dashboard = createMockPluginDashboard();
    render(
      <DashboardCard
        title="Test Dashboard"
        imageUrl="https://example.com/image.png"
        dashboard={dashboard}
        onClick={mockOnClick}
        kind="suggested_dashboard"
      />
    );

    const image = screen.getByRole('img', { name: 'Test Dashboard' });
    expect(image).toBeInTheDocument();
    expect(image).toHaveAttribute('src', 'https://example.com/image.png');
  });

  it('should show "No preview available" when imageUrl is not provided', () => {
    const dashboard = createMockPluginDashboard();
    render(
      <DashboardCard title="Test Dashboard" dashboard={dashboard} onClick={mockOnClick} kind="suggested_dashboard" />
    );

    expect(screen.getByText('No preview available')).toBeInTheDocument();
    expect(screen.queryByRole('img')).not.toBeInTheDocument();
  });

  it('should render description when provided', () => {
    const dashboard = createMockPluginDashboard({ description: 'My custom description' });
    render(
      <DashboardCard title="Test Dashboard" dashboard={dashboard} onClick={mockOnClick} kind="suggested_dashboard" />
    );

    expect(screen.getByText('My custom description')).toBeInTheDocument();
  });

  it('should not render a description when it is empty', () => {
    const dashboard = createMockPluginDashboard({ description: '' });
    render(
      <DashboardCard title="Test Dashboard" dashboard={dashboard} onClick={mockOnClick} kind="suggested_dashboard" />
    );

    expect(screen.getByRole('heading', { name: 'Test Dashboard' })).toBeInTheDocument();
    expect(screen.queryByTestId('dashboard-card-description')).not.toBeInTheDocument();
  });

  describe('Button interactions', () => {
    it('should trigger onClick when button is clicked', async () => {
      const { user } = render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          kind="suggested_dashboard"
        />
      );

      await user.click(screen.getByRole('button', { name: 'View dashboard: Test Dashboard' }));

      expect(mockOnClick).toHaveBeenCalledTimes(1);
    });

    it('should display template button text', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          kind="template_dashboard"
        />
      );

      expect(screen.getByRole('button', { name: 'View template: Test Dashboard' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'View dashboard: Test Dashboard' })).not.toBeInTheDocument();
    });

    it('should display dashboard button text', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          kind="suggested_dashboard"
        />
      );

      expect(screen.getByRole('button', { name: 'View dashboard: Test Dashboard' })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'View template: Test Dashboard' })).not.toBeInTheDocument();
    });
  });

  describe('Customize with Assistant', () => {
    it('stays open, busy, until the Assistant has the dashboard', async () => {
      useAssistantMock.mockReturnValue({
        isLoading: false,
        isAvailable: true,
        openAssistant: mockOpenAssistant,
      } as unknown as AssistantHook);
      let handOver!: () => void;
      const onCustomizeWithAssistant = jest.fn(
        () =>
          new Promise<void>((resolve) => {
            handOver = resolve;
          })
      );
      const onClose = jest.fn();
      const { user } = render(
        <DashboardCard
          title="DORA"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          onClose={onClose}
          kind="template_dashboard"
          showAssistantButton
          onCustomizeWithAssistant={onCustomizeWithAssistant}
        />
      );
      const customize = screen.getByRole('button', { name: 'Customize with Assistant: DORA' });

      await user.click(customize);

      expect(onCustomizeWithAssistant).toHaveBeenCalledTimes(1);
      expect(customize).toBeDisabled();
      expect(screen.getByRole('button', { name: 'View template: DORA' })).toBeDisabled();
      expect(onClose).not.toHaveBeenCalled();

      await act(async () => handOver());

      expect(onClose).toHaveBeenCalledTimes(1);
      expect(customize).toBeEnabled();
      expect(mockOpenAssistant).not.toHaveBeenCalled();
    });
  });

  describe('Select mode', () => {
    it('picks the card when it is clicked, instead of opening it', async () => {
      const onSelect = jest.fn();
      const { user } = render(
        <DashboardCard
          title="RED metrics"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          onSelect={onSelect}
          kind="template_dashboard"
        />
      );

      await user.click(screen.getByRole('button', { name: 'Attach template: RED metrics' }));

      expect(onSelect).toHaveBeenCalledTimes(1);
      expect(mockOnClick).not.toHaveBeenCalled();
      expect(screen.queryByRole('button', { name: 'View template: RED metrics' })).not.toBeInTheDocument();
    });

    it('offers a Preview button apart from picking when the caller can preview', async () => {
      const onPreview = jest.fn();
      const onSelect = jest.fn();
      const { user } = render(
        <DashboardCard
          title="RED metrics"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          onSelect={onSelect}
          onPreview={onPreview}
          kind="template_dashboard"
        />
      );

      await user.click(screen.getByRole('button', { name: 'Preview template: RED metrics' }));

      expect(onPreview).toHaveBeenCalledTimes(1);
      expect(onSelect).not.toHaveBeenCalled();
    });

    it('has no Preview action without a preview handler', () => {
      render(
        <DashboardCard
          title="RED metrics"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          onSelect={jest.fn()}
          kind="template_dashboard"
        />
      );

      expect(screen.queryByRole('button', { name: 'Preview template: RED metrics' })).not.toBeInTheDocument();
    });

    it('says a Grafana template is provisioned by Grafana, in the picker only', () => {
      const { rerender } = render(
        <DashboardCard
          title="RED metrics"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          onSelect={jest.fn()}
          kind="template_dashboard"
        />
      );

      expect(screen.getByText('Provisioned by').closest('p')).toHaveTextContent('Provisioned by Grafana');

      rerender(
        <DashboardCard
          title="RED metrics"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          kind="template_dashboard"
        />
      );

      expect(screen.queryByText('Provisioned by')).not.toBeInTheDocument();
    });

    it('keeps a picker card to its title and author', () => {
      render(
        <DashboardCard
          title="Checkout service"
          dashboard={createMockCustomTemplateDashboard({ description: 'A custom template description' })}
          onClick={mockOnClick}
          onSelect={jest.fn()}
          tags={['observability']}
          createdByName="Jane"
          kind="custom_dashboard_template"
        />
      );

      expect(screen.getByText('Checkout service')).toBeInTheDocument();
      expect(screen.getByText('Created by:').closest('p')).toHaveTextContent('Created by: Jane');
      expect(screen.queryByTestId('dashboard-card-description')).not.toBeInTheDocument();
      expect(screen.queryByText('observability')).not.toBeInTheDocument();
    });
  });

  describe('Badge display', () => {
    it('should show datasource-provided badge when flag is true', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          showDatasourceProvidedBadge={true}
          kind="suggested_dashboard"
        />
      );

      expect(screen.getByText('Data source provided')).toBeInTheDocument();
    });

    it('should not show badge when flag is false', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          showDatasourceProvidedBadge={false}
          kind="suggested_dashboard"
        />
      );

      expect(screen.queryByText('Data source provided')).not.toBeInTheDocument();
    });

    it('should not show badge by default', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          kind="suggested_dashboard"
        />
      );

      expect(screen.queryByText('Data source provided')).not.toBeInTheDocument();
    });

    it('should show community badge when showCommunityBadge is true', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          showCommunityBadge={true}
          kind="suggested_dashboard"
        />
      );

      expect(screen.getByText('Community')).toBeInTheDocument();
    });

    it('should not show community badge when showCommunityBadge is false', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          showCommunityBadge={false}
          kind="suggested_dashboard"
        />
      );

      expect(screen.queryByText('Community')).not.toBeInTheDocument();
    });
  });

  describe('Details tooltip', () => {
    it('should show details icon button when details are provided', () => {
      const details = createMockDetails();
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          details={details}
          onClick={mockOnClick}
          kind="suggested_dashboard"
        />
      );

      expect(screen.getByRole('button', { name: 'Details' })).toBeInTheDocument();
    });

    it('should not show details icon button when details are not provided', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          kind="suggested_dashboard"
        />
      );

      expect(screen.queryByRole('button', { name: 'Details' })).not.toBeInTheDocument();
    });

    it('should display details information in tooltip', async () => {
      const details = createMockDetails({
        id: '456',
        datasource: 'Loki',
        dependencies: ['Loki', 'Prometheus'],
        publishedBy: 'Grafana Labs',
        lastUpdate: '15 Dec 2024',
        grafanaComUrl: 'https://grafana.com/grafana/dashboards/456-loki/',
      });

      const { user } = render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          details={details}
          onClick={mockOnClick}
          kind="suggested_dashboard"
        />
      );

      await user.hover(screen.getByRole('button', { name: 'Details' }));

      expect(await screen.findByText('456')).toBeInTheDocument();
      expect(screen.getByText('Loki')).toBeInTheDocument();
      expect(screen.getByText('Loki | Prometheus')).toBeInTheDocument();
      expect(screen.getByText('Grafana Labs')).toBeInTheDocument();
      expect(screen.getByText('15 Dec 2024')).toBeInTheDocument();
      expect(screen.getByRole('link', { name: 'View on Grafana.com' })).toHaveAttribute(
        'href',
        'https://grafana.com/grafana/dashboards/456-loki/'
      );
    });

    it('should not show Grafana.com link when grafanaComUrl is not provided', async () => {
      const details = createMockDetails({ grafanaComUrl: undefined });

      const { user } = render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          details={details}
          onClick={mockOnClick}
          kind="suggested_dashboard"
        />
      );

      await user.hover(screen.getByRole('button', { name: 'Details' }));

      expect(await screen.findByText('123')).toBeInTheDocument();
      expect(screen.queryByRole('link', { name: 'View on Grafana.com' })).not.toBeInTheDocument();
    });
  });

  describe('Image handling', () => {
    it('should render image correctly for logo vs thumbnail', () => {
      const { rerender } = render(
        <DashboardCard
          title="Test Dashboard"
          imageUrl="https://example.com/logo.png"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          isLogo={true}
          kind="suggested_dashboard"
        />
      );

      let image = screen.getByRole('img');
      expect(image).toBeInTheDocument();
      expect(image).toHaveAttribute('src', 'https://example.com/logo.png');

      rerender(
        <DashboardCard
          title="Test Dashboard"
          imageUrl="https://example.com/screenshot.png"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          isLogo={false}
          kind="suggested_dashboard"
        />
      );

      image = screen.getByRole('img');
      expect(image).toBeInTheDocument();
      expect(image).toHaveAttribute('src', 'https://example.com/screenshot.png');
    });

    it('should render image when dimThumbnail is true', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          imageUrl="https://example.com/screenshot.png"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          dimThumbnail={true}
          showDatasourceProvidedBadge={true}
          kind="suggested_dashboard"
        />
      );

      const image = screen.getByRole('img');
      expect(image).toBeInTheDocument();
      expect(image).toHaveAttribute('src', 'https://example.com/screenshot.png');
    });
  });

  describe('GnetDashboard support', () => {
    it('should render with GnetDashboard', () => {
      const dashboard = createMockGnetDashboard({ name: 'Community Dashboard' });
      render(
        <DashboardCard
          title="Community Dashboard"
          dashboard={dashboard}
          onClick={mockOnClick}
          kind="suggested_dashboard"
        />
      );

      expect(screen.getByRole('heading', { name: 'Community Dashboard' })).toBeInTheDocument();
    });
  });

  describe('Compatibility badge', () => {
    testWithFeatureToggles({ enable: ['dashboardValidatorApp'] });

    it('should show Check button when showCompatibilityBadge={true} and onCompatibilityCheck is provided', () => {
      const mockOnCompatibilityCheck = jest.fn();
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          showCompatibilityBadge={true}
          onCompatibilityCheck={mockOnCompatibilityCheck}
          kind="suggested_dashboard"
        />
      );

      expect(screen.getByRole('button', { name: 'Check compatibility' })).toBeInTheDocument();
    });

    it('should not show compatibility badge when showCompatibilityBadge={false}', () => {
      const mockOnCompatibilityCheck = jest.fn();
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          showCompatibilityBadge={false}
          onCompatibilityCheck={mockOnCompatibilityCheck}
          kind="suggested_dashboard"
        />
      );

      expect(screen.queryByRole('button', { name: 'Check compatibility' })).not.toBeInTheDocument();
    });

    it('should not show compatibility badge when onCompatibilityCheck is not provided', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          showCompatibilityBadge={true}
          kind="suggested_dashboard"
        />
      );

      expect(screen.queryByRole('button', { name: 'Check compatibility' })).not.toBeInTheDocument();
    });

    it('should call onCompatibilityCheck when Check button is clicked', async () => {
      const mockOnCompatibilityCheck = jest.fn();
      const { user } = render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          showCompatibilityBadge={true}
          onCompatibilityCheck={mockOnCompatibilityCheck}
          kind="suggested_dashboard"
        />
      );

      await user.click(screen.getByRole('button', { name: 'Check compatibility' }));

      expect(mockOnCompatibilityCheck).toHaveBeenCalledTimes(1);
    });

    it('should prevent event propagation when Check button is clicked', async () => {
      const mockOnCompatibilityCheck = jest.fn();
      const mockParentClick = jest.fn();
      const { user } = render(
        <div onClick={mockParentClick}>
          <DashboardCard
            title="Test Dashboard"
            dashboard={createMockPluginDashboard()}
            onClick={mockOnClick}
            showCompatibilityBadge={true}
            onCompatibilityCheck={mockOnCompatibilityCheck}
            kind="suggested_dashboard"
          />
        </div>
      );

      await user.click(screen.getByRole('button', { name: 'Check compatibility' }));

      expect(mockParentClick).not.toHaveBeenCalled();
      expect(mockOnCompatibilityCheck).toHaveBeenCalledTimes(1);
    });

    it('should show success badge with score when compatibilityState has success status', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          showCompatibilityBadge={true}
          onCompatibilityCheck={jest.fn()}
          compatibilityState={{ status: 'success', score: 85, metricsFound: 17, metricsTotal: 20 }}
          kind="suggested_dashboard"
        />
      );

      expect(screen.getByTestId('compatibility-badge-success')).toBeInTheDocument();
      expect(screen.getByText('85% compatible')).toBeInTheDocument();
    });

    it('should show loading state when compatibilityState has loading status', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          showCompatibilityBadge={true}
          onCompatibilityCheck={jest.fn()}
          compatibilityState={{ status: 'loading' }}
          kind="suggested_dashboard"
        />
      );

      expect(screen.getByTestId('compatibility-badge-loading')).toBeInTheDocument();
    });

    it('should render buttons in correct order: details (in title), primary, compatibility badge', () => {
      const details = createMockDetails();
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockPluginDashboard()}
          onClick={mockOnClick}
          details={details}
          showCompatibilityBadge={true}
          onCompatibilityCheck={jest.fn()}
          kind="suggested_dashboard"
        />
      );

      // With dashboardValidatorApp enabled, details button moves into the title row
      const buttons = screen.getAllByRole('button');
      expect(buttons[0]).toHaveAttribute('aria-label', 'Details');
      expect(buttons[1]).toHaveTextContent('View dashboard');
      expect(buttons[2]).toHaveTextContent('Check compatibility');
    });
  });

  describe('dashboardValidatorApp Feature Flag Gating', () => {
    describe('when dashboardValidatorApp is disabled', () => {
      testWithFeatureToggles({ disable: ['dashboardValidatorApp'] });

      it('should hide compatibility badge even when showCompatibilityBadge is true', () => {
        const mockOnCompatibilityCheck = jest.fn();

        render(
          <DashboardCard
            title="Test Dashboard"
            dashboard={createMockPluginDashboard()}
            onClick={jest.fn()}
            showCompatibilityBadge={true}
            onCompatibilityCheck={mockOnCompatibilityCheck}
            kind="suggested_dashboard"
          />
        );

        expect(screen.queryByRole('button', { name: /Check/i })).not.toBeInTheDocument();
      });
    });

    describe('when dashboardValidatorApp is enabled', () => {
      testWithFeatureToggles({ enable: ['dashboardValidatorApp'] });

      it('should show compatibility badge when showCompatibilityBadge is true', () => {
        const mockOnCompatibilityCheck = jest.fn();

        render(
          <DashboardCard
            title="Test Dashboard"
            dashboard={createMockPluginDashboard()}
            onClick={jest.fn()}
            showCompatibilityBadge={true}
            onCompatibilityCheck={mockOnCompatibilityCheck}
            kind="suggested_dashboard"
          />
        );

        expect(screen.getByRole('button', { name: /Check/i })).toBeInTheDocument();
      });
    });
  });

  describe('Assistant button', () => {
    const mockOnClose = jest.fn();

    beforeEach(() => {
      // Enable assistant for these tests
      useAssistantMock.mockReturnValue({
        isLoading: false,
        isAvailable: true,
        openAssistant: mockOpenAssistant,
      } as unknown as AssistantHook);
    });

    it('should show Assistant button when assistant is available and showAssistantButton is true', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          kind="template_dashboard"
          showAssistantButton
        />
      );

      expect(screen.getByRole('button', { name: /Customize with Assistant/i })).toBeInTheDocument();
    });

    it('should not show Assistant button when showAssistantButton is false', () => {
      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          kind="template_dashboard"
          showAssistantButton={false}
        />
      );

      expect(screen.queryByRole('button', { name: /Customize with Assistant/i })).not.toBeInTheDocument();
    });

    it('should not show Assistant button when assistant is unavailable', () => {
      useAssistantMock.mockReturnValue({
        isLoading: false,
        isAvailable: false,
        openAssistant: mockOpenAssistant,
      } as unknown as AssistantHook);

      render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          kind="template_dashboard"
          showAssistantButton
        />
      );

      expect(screen.queryByRole('button', { name: /Customize with Assistant/i })).not.toBeInTheDocument();
    });

    it('should open assistant when Assistant button is clicked', async () => {
      const { user } = render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          kind="template_dashboard"
          showAssistantButton
        />
      );

      await user.click(screen.getByRole('button', { name: /Customize with Assistant/i }));

      expect(mockOpenAssistant).toHaveBeenCalledWith(
        expect.objectContaining({
          origin: 'dashboard-library/use-dashboard',
          mode: 'dashboarding',
          autoSend: true,
        })
      );
    });

    it('should call onClick when Assistant button is clicked', async () => {
      const { user } = render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          kind="template_dashboard"
          showAssistantButton
        />
      );

      await user.click(screen.getByRole('button', { name: /Customize with Assistant/i }));

      expect(mockOnClick).toHaveBeenCalledTimes(1);
    });

    it('hands what the Assistant opens with to onCustomizeWithAssistant instead of opening it', async () => {
      const onCustomizeWithAssistant = jest.fn();
      const { user } = render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          onClose={mockOnClose}
          onCustomizeWithAssistant={onCustomizeWithAssistant}
          kind="template_dashboard"
          showAssistantButton
        />
      );

      await user.click(screen.getByRole('button', { name: /Customize with Assistant/i }));

      expect(onCustomizeWithAssistant).toHaveBeenCalledWith(
        expect.objectContaining({ origin: 'dashboard-library/use-dashboard', mode: 'dashboarding', autoSend: true })
      );
      expect(mockOnClose).toHaveBeenCalledTimes(1);
      expect(mockOpenAssistant).not.toHaveBeenCalled();
      expect(mockOnClick).not.toHaveBeenCalled();
    });

    it('should call onClose when Assistant button is clicked', async () => {
      const { user } = render(
        <DashboardCard
          title="Test Dashboard"
          dashboard={createMockGnetDashboard()}
          onClick={mockOnClick}
          onClose={mockOnClose}
          kind="template_dashboard"
          showAssistantButton
        />
      );

      await user.click(screen.getByRole('button', { name: /Customize with Assistant/i }));

      expect(mockOnClose).toHaveBeenCalledTimes(1);
    });
  });

  describe('Custom template kind', () => {
    it('should render exactly one heading containing the title', () => {
      const dashboard = createMockCustomTemplateDashboard({ description: 'A custom template description' });
      render(
        <DashboardCard
          title="My Custom Template"
          dashboard={dashboard}
          onClick={mockOnClick}
          kind="custom_dashboard_template"
        />
      );

      const headings = screen.getAllByRole('heading', { name: 'My Custom Template' });
      expect(headings).toHaveLength(1);
    });

    it('should render the description in the bottom section', () => {
      const dashboard = createMockCustomTemplateDashboard({ description: 'A custom template description' });
      render(
        <DashboardCard
          title="My Custom Template"
          dashboard={dashboard}
          onClick={mockOnClick}
          kind="custom_dashboard_template"
        />
      );

      const descriptions = screen.getAllByTestId('dashboard-card-description');
      expect(descriptions).toHaveLength(1);
      expect(descriptions[0]).toHaveTextContent('A custom template description');
    });

    it('should render the "No preview available" placeholder when there is no image', () => {
      const dashboard = createMockCustomTemplateDashboard();
      render(
        <DashboardCard
          title="My Custom Template"
          dashboard={dashboard}
          onClick={mockOnClick}
          kind="custom_dashboard_template"
        />
      );

      expect(screen.getByText('No preview available')).toBeInTheDocument();
    });

    it('should render the preview image alongside the title and description in the bottom section', () => {
      const dashboard = createMockCustomTemplateDashboard({ description: 'A custom template description' });
      render(
        <DashboardCard
          title="My Custom Template"
          dashboard={dashboard}
          onClick={mockOnClick}
          kind="custom_dashboard_template"
          imageUrl="https://example.com/preview.png"
        />
      );

      expect(screen.getByRole('img', { name: 'My Custom Template' })).toHaveAttribute(
        'src',
        'https://example.com/preview.png'
      );
      expect(screen.getByRole('heading', { name: 'My Custom Template' })).toBeInTheDocument();
      expect(screen.getByTestId('dashboard-card-description')).toHaveTextContent('A custom template description');
      expect(screen.queryByText('No preview available')).not.toBeInTheDocument();
    });

    it('should render "Created by:" line with creator name when createdByName is provided', () => {
      const dashboard = createMockCustomTemplateDashboard();
      render(
        <DashboardCard
          title="My Custom Template"
          dashboard={dashboard}
          onClick={mockOnClick}
          kind="custom_dashboard_template"
          createdByName="Jane Doe"
        />
      );

      expect(screen.getByText('Created by:')).toBeInTheDocument();
      expect(screen.getByText('Jane Doe')).toBeInTheDocument();
    });

    it('should not render "Created by:" line when createdByName is undefined', () => {
      const dashboard = createMockCustomTemplateDashboard();
      render(
        <DashboardCard
          title="My Custom Template"
          dashboard={dashboard}
          onClick={mockOnClick}
          kind="custom_dashboard_template"
        />
      );

      expect(screen.queryByText('Created by:')).not.toBeInTheDocument();
    });

    it('should not render "Created by:" line for non-custom kinds even when createdByName is provided', () => {
      const dashboard = createMockGnetDashboard();
      render(
        <DashboardCard
          title="Template Dashboard"
          dashboard={dashboard}
          onClick={mockOnClick}
          kind="template_dashboard"
          createdByName="Jane Doe"
        />
      );

      expect(screen.queryByText('Created by:')).not.toBeInTheDocument();
    });

    it('should render the "Use template" button (not "View template" or "View dashboard")', () => {
      render(
        <DashboardCard
          title="My Custom Template"
          dashboard={createMockCustomTemplateDashboard()}
          onClick={mockOnClick}
          kind="custom_dashboard_template"
        />
      );

      expect(screen.getByRole('button', { name: 'Use template: My Custom Template' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Use template: My Custom Template' })).toHaveTextContent(
        'Use template'
      );
    });

    it('should show Edit in the actions menu when onEdit is provided', async () => {
      const mockOnEdit = jest.fn();
      const { user } = render(
        <DashboardCard
          title="My Custom Template"
          dashboard={createMockCustomTemplateDashboard()}
          onClick={mockOnClick}
          onEdit={mockOnEdit}
          kind="custom_dashboard_template"
        />
      );

      await user.click(screen.getByRole('button', { name: 'More actions for My Custom Template' }));

      expect(screen.getByRole('menuitem', { name: 'Edit template: My Custom Template' })).toBeInTheDocument();
    });

    it('should render tags when provided', () => {
      render(
        <DashboardCard
          title="My Custom Template"
          dashboard={createMockCustomTemplateDashboard()}
          onClick={mockOnClick}
          kind="custom_dashboard_template"
          tags={['observability', 'team-a']}
        />
      );

      expect(screen.getByText('observability')).toBeInTheDocument();
      expect(screen.getByText('team-a')).toBeInTheDocument();
    });

    it('should not render a description when a custom template has none', () => {
      const dashboard = createMockCustomTemplateDashboard({ description: '' });
      render(
        <DashboardCard
          title="My Custom Template"
          dashboard={dashboard}
          onClick={mockOnClick}
          kind="custom_dashboard_template"
        />
      );

      expect(screen.queryByTestId('dashboard-card-description')).not.toBeInTheDocument();
    });

    it('should call onEdit when the Edit menu item is clicked', async () => {
      const mockOnEdit = jest.fn();
      const { user } = render(
        <DashboardCard
          title="My Custom Template"
          dashboard={createMockCustomTemplateDashboard()}
          onClick={mockOnClick}
          onEdit={mockOnEdit}
          kind="custom_dashboard_template"
        />
      );

      await user.click(screen.getByRole('button', { name: 'More actions for My Custom Template' }));
      await user.click(screen.getByRole('menuitem', { name: 'Edit template: My Custom Template' }));

      expect(mockOnEdit).toHaveBeenCalledTimes(1);
      expect(mockOnClick).not.toHaveBeenCalled();
    });

    it('should confirm in place before calling onDelete', async () => {
      const mockOnDelete = jest.fn();
      const { user } = render(
        <DashboardCard
          title="My Custom Template"
          dashboard={createMockCustomTemplateDashboard()}
          onClick={mockOnClick}
          onDelete={mockOnDelete}
          kind="custom_dashboard_template"
        />
      );

      await user.click(screen.getByRole('button', { name: 'More actions for My Custom Template' }));
      await user.click(screen.getByRole('menuitem', { name: 'Delete template: My Custom Template' }));

      // The confirmation replaces this card's content; onDelete must not fire until confirmed.
      expect(screen.getByText('Delete this template?')).toBeInTheDocument();
      expect(mockOnDelete).not.toHaveBeenCalled();

      await user.type(await screen.findByTestId(selectors.pages.ConfirmModal.input), 'Delete');
      await user.click(screen.getByRole('button', { name: 'Delete' }));

      expect(mockOnDelete).toHaveBeenCalledTimes(1);
      expect(mockOnClick).not.toHaveBeenCalled();
    });

    it('should not call onDelete when the deletion is cancelled', async () => {
      const mockOnDelete = jest.fn();
      const { user } = render(
        <DashboardCard
          title="My Custom Template"
          dashboard={createMockCustomTemplateDashboard()}
          onClick={mockOnClick}
          onDelete={mockOnDelete}
          kind="custom_dashboard_template"
        />
      );

      await user.click(screen.getByRole('button', { name: 'More actions for My Custom Template' }));
      await user.click(screen.getByRole('menuitem', { name: 'Delete template: My Custom Template' }));
      await user.click(screen.getByRole('button', { name: 'Cancel' }));

      expect(mockOnDelete).not.toHaveBeenCalled();
      // The card returns to its normal state.
      expect(screen.getByRole('button', { name: 'Use template: My Custom Template' })).toBeInTheDocument();
    });

    it('should call onClick when the primary "Use template" button is clicked', async () => {
      const { user } = render(
        <DashboardCard
          title="My Custom Template"
          dashboard={createMockCustomTemplateDashboard()}
          onClick={mockOnClick}
          kind="custom_dashboard_template"
        />
      );

      await user.click(screen.getByRole('button', { name: 'Use template: My Custom Template' }));

      expect(mockOnClick).toHaveBeenCalledTimes(1);
    });
  });
});
