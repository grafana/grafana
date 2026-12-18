import { fireEvent, screen } from '@testing-library/react';

import { type PanelData } from '@grafana/data';
import { type QueryGroupOptions } from 'app/types/query';

import { renderWithQueryEditorProvider, mockOptions, mockActions } from '../testUtils';

import { QueryEditorDetailsSidebar } from './QueryEditorDetailsSidebar';

describe('QueryEditorDetailsSidebar', () => {
  const mockCloseSidebar = jest.fn();

  const defaultQrState: { queries: never[]; data: PanelData | undefined } = {
    queries: [],
    data: {
      request: {
        maxDataPoints: 1000,
        interval: '15s',
      },
    } as unknown as PanelData,
  };

  beforeEach(() => {
    jest.clearAllMocks();
  });

  const renderSidebar = (
    options: QueryGroupOptions = mockOptions,
    qrState: { queries: never[]; data: PanelData | undefined } = defaultQrState
  ) => {
    return renderWithQueryEditorProvider(<QueryEditorDetailsSidebar />, {
      qrState,
      uiStateOverrides: {
        queryOptions: {
          options,
          isQueryOptionsOpen: true,
          openSidebar: jest.fn(),
          closeSidebar: mockCloseSidebar,
          focusedField: null,
        },
      },
    });
  };

  it('should render all query options fields', () => {
    renderSidebar();

    expect(screen.getByLabelText('Max data points')).toBeInTheDocument();
    expect(screen.getByLabelText('Min interval')).toBeInTheDocument();
    expect(screen.getByText('Interval')).toBeInTheDocument();
    expect(screen.getByLabelText('Relative time')).toBeInTheDocument();
    expect(screen.getByLabelText('Time shift')).toBeInTheDocument();
  });

  it('should close sidebar when clicking outside', async () => {
    const { user } = renderSidebar();

    // ClickOutsideWrapper calls closeSidebar when a click lands outside the sidebar.
    // Simulate by clicking the document body directly.
    await user.click(document.body);

    expect(mockCloseSidebar).toHaveBeenCalled();
  });

  describe('maxDataPoints input', () => {
    it('should call onQueryOptionsChange with updated maxDataPoints on blur', () => {
      renderSidebar();

      const input = screen.getByLabelText('Max data points');
      fireEvent.change(input, { target: { value: '500' } });
      fireEvent.blur(input);

      expect(mockActions.onQueryOptionsChange).toHaveBeenCalledWith(
        expect.objectContaining({
          maxDataPoints: 500,
        })
      );
    });

    it('should set maxDataPoints to null for invalid input', () => {
      renderSidebar();

      const input = screen.getByLabelText('Max data points');
      fireEvent.change(input, { target: { value: 'abc' } });
      fireEvent.blur(input);

      expect(mockActions.onQueryOptionsChange).toHaveBeenCalledWith(
        expect.objectContaining({
          maxDataPoints: null,
        })
      );
    });

    it('should set maxDataPoints to null for zero', () => {
      renderSidebar();

      const input = screen.getByLabelText('Max data points');
      fireEvent.change(input, { target: { value: '0' } });
      fireEvent.blur(input);

      expect(mockActions.onQueryOptionsChange).toHaveBeenCalledWith(
        expect.objectContaining({
          maxDataPoints: null,
        })
      );
    });
  });

  describe('minInterval input', () => {
    it('should call onQueryOptionsChange with updated minInterval on blur', () => {
      renderSidebar();

      const input = screen.getByLabelText('Min interval');
      fireEvent.change(input, { target: { value: '10s' } });
      fireEvent.blur(input);

      expect(mockActions.onQueryOptionsChange).toHaveBeenCalledWith(
        expect.objectContaining({
          minInterval: '10s',
        })
      );
    });

    it('should set minInterval to null for empty input', () => {
      const optionsWithMinInterval = {
        ...mockOptions,
        minInterval: '5s',
      };

      renderSidebar(optionsWithMinInterval);

      const input = screen.getByLabelText('Min interval');
      fireEvent.change(input, { target: { value: '' } });
      fireEvent.blur(input);

      expect(mockActions.onQueryOptionsChange).toHaveBeenCalledWith(
        expect.objectContaining({
          minInterval: null,
        })
      );
    });
  });

  describe('relativeTime input', () => {
    it('should call onQueryOptionsChange with valid relative time', () => {
      renderSidebar();

      const input = screen.getByLabelText('Relative time');
      fireEvent.change(input, { target: { value: '1h' } });
      fireEvent.blur(input);

      expect(mockActions.onQueryOptionsChange).toHaveBeenCalledWith(
        expect.objectContaining({
          timeRange: expect.objectContaining({
            from: '1h',
          }),
        })
      );
    });
  });

  describe('timeShift input', () => {
    it('should call onQueryOptionsChange with valid time shift', () => {
      renderSidebar();

      const input = screen.getByLabelText('Time shift');
      fireEvent.change(input, { target: { value: '2h' } });
      fireEvent.blur(input);

      expect(mockActions.onQueryOptionsChange).toHaveBeenCalledWith(
        expect.objectContaining({
          timeRange: expect.objectContaining({
            shift: '2h',
          }),
        })
      );
    });
  });

  describe('time span validation', () => {
    const errorMessage = 'Not a valid time span. Use a value such as 5m or 1h.';

    it.each([
      { label: 'Min interval', saved: { minInterval: '10s' } },
      { label: 'Relative time', saved: { timeRange: expect.objectContaining({ from: '10s' }) } },
      { label: 'Time shift', saved: { timeRange: expect.objectContaining({ shift: '10s' }) } },
    ])('flags an invalid $label without saving, then clears the error and saves once fixed', ({ label, saved }) => {
      renderSidebar();

      const input = screen.getByRole('textbox', { name: label });
      fireEvent.change(input, { target: { value: 'nonsense' } });
      fireEvent.blur(input);

      expect(input).toHaveAttribute('aria-invalid', 'true');
      expect(input).toHaveAccessibleDescription(errorMessage);
      expect(screen.getByRole('alert')).toHaveTextContent(errorMessage);
      expect(input).toHaveValue('nonsense');
      expect(mockActions.onQueryOptionsChange).not.toHaveBeenCalled();

      fireEvent.change(input, { target: { value: '10s' } });
      fireEvent.blur(input);

      expect(input).toHaveAttribute('aria-invalid', 'false');
      expect(input).not.toHaveAttribute('aria-describedby');
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
      expect(mockActions.onQueryOptionsChange).toHaveBeenCalledWith(expect.objectContaining(saved));
    });

    it('clears the error when an invalid field is emptied', () => {
      renderSidebar();

      const input = screen.getByRole('textbox', { name: 'Relative time' });
      fireEvent.change(input, { target: { value: 'nonsense' } });
      fireEvent.blur(input);
      expect(input).toHaveAttribute('aria-invalid', 'true');

      fireEvent.change(input, { target: { value: '' } });
      fireEvent.blur(input);

      expect(input).toHaveAttribute('aria-invalid', 'false');
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    });

    it('closes the sidebar without saving when an invalid value is focused on outside click', async () => {
      const { user } = renderSidebar();

      await user.type(screen.getByRole('textbox', { name: 'Time shift' }), 'nonsense');
      await user.click(document.body);

      expect(mockCloseSidebar).toHaveBeenCalled();
      expect(mockActions.onQueryOptionsChange).not.toHaveBeenCalled();
    });

    it('saves a valid value focused on outside click before closing the sidebar', async () => {
      const { user } = renderSidebar();

      await user.type(screen.getByRole('textbox', { name: 'Time shift' }), '2h');
      await user.click(document.body);

      expect(mockActions.onQueryOptionsChange).toHaveBeenCalledWith(
        expect.objectContaining({ timeRange: expect.objectContaining({ shift: '2h' }) })
      );
      expect(mockCloseSidebar).toHaveBeenCalled();
    });
  });

  describe('computed interval display', () => {
    it('should display computed interval from data request', () => {
      renderSidebar();

      // Interval is rendered as a disabled input — use getByDisplayValue.
      expect(screen.getByDisplayValue('15s')).toBeInTheDocument();
    });

    it('should display dash when interval is not available', () => {
      const qrStateWithoutInterval = {
        queries: [],
        data: undefined,
      };

      renderSidebar(mockOptions, qrStateWithoutInterval);

      // Should show "-" in the disabled interval input when no interval is available.
      expect(screen.getByDisplayValue('-')).toBeInTheDocument();
    });
  });
});
