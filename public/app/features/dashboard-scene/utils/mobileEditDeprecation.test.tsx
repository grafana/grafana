import { cleanup, screen } from '@testing-library/react';
import { render } from 'test/test-utils';

import { AppEvents } from '@grafana/data';
import { locationService } from '@grafana/runtime';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { appEvents } from 'app/core/app_events';
import {
  setDesktopViewport,
  setMobileViewport,
  setNarrowDesktopViewport,
  testWithViewport,
} from 'app/features/dashboard-scene/utils/mobileViewportTestUtils';

import { DashboardScene } from '../scene/DashboardScene';

import {
  isEditEntryBlocked,
  isMobileEditDeprecated,
  notifyMobileEditNotAvailable,
  redirectAwayFromMobileEdit,
  useIsMobileEditDeprecated,
} from './mobileEditDeprecation';

const mockUseMediaQueryMinWidth = jest.fn();

jest.mock('app/core/hooks/useMediaQueryMinWidth', () => ({
  useMediaQueryMinWidth: () => mockUseMediaQueryMinWidth(),
}));

describe('isMobileEditDeprecated', () => {
  it('is true when the viewport is narrower than the sm breakpoint', () => {
    setMobileViewport();

    expect(isMobileEditDeprecated()).toBe(true);
  });

  it('is false when the viewport is at least the sm breakpoint', () => {
    setDesktopViewport();

    expect(isMobileEditDeprecated()).toBe(false);
  });

  it('is false on a narrow viewport with a mouse-primary device, such as a zoomed desktop browser', () => {
    setNarrowDesktopViewport();

    expect(isMobileEditDeprecated()).toBe(false);
  });
});

describe('isEditEntryBlocked', () => {
  function buildScene(state?: Partial<ConstructorParameters<typeof DashboardScene>[0]>) {
    return new DashboardScene({ title: 'hello', meta: { canEdit: true }, ...state });
  }

  testWithViewport('mobile');

  afterEach(() => {
    setTestFlags({});
  });

  it('blocks a dashboard that is not editing', () => {
    expect(isEditEntryBlocked(buildScene())).toBe(true);
  });

  it('does not block a session already in full editing, so a viewport change mid-session is harmless', () => {
    expect(isEditEntryBlocked(buildScene({ isEditing: true }))).toBe(false);
  });

  it('blocks a Viewing session, which is still isEditing but cannot switch back to Editing', () => {
    setTestFlags({
      dashboardNewLayouts: true,
      'grafana.dashboardPreviewMode': true,
    });

    expect(isEditEntryBlocked(buildScene({ isEditing: true, mode: 'view' }))).toBe(true);
  });

  it('does not block anything once the viewport is at least the sm breakpoint', () => {
    setDesktopViewport();

    expect(isEditEntryBlocked(buildScene())).toBe(false);
  });
});

function Probe() {
  return <span>{useIsMobileEditDeprecated() ? 'blocked' : 'allowed'}</span>;
}

function setup({ isAtLeastSm, isTouchPrimary = true }: { isAtLeastSm: boolean; isTouchPrimary?: boolean }) {
  mockUseMediaQueryMinWidth.mockReturnValue(isAtLeastSm);
  if (isTouchPrimary) {
    setMobileViewport();
  } else {
    setNarrowDesktopViewport();
  }
  render(<Probe />);
}

describe('useIsMobileEditDeprecated', () => {
  afterEach(() => {
    cleanup();
    mockUseMediaQueryMinWidth.mockReset();
  });

  it('is blocked when the viewport is below the sm breakpoint', () => {
    setup({ isAtLeastSm: false });

    expect(screen.getByText('blocked')).toBeInTheDocument();
  });

  it('is allowed when the viewport is at least the sm breakpoint', () => {
    setup({ isAtLeastSm: true });

    expect(screen.getByText('allowed')).toBeInTheDocument();
  });

  it('is allowed below the sm breakpoint when the primary input is a mouse, such as a zoomed desktop browser', () => {
    setup({ isAtLeastSm: false, isTouchPrimary: false });

    expect(screen.getByText('allowed')).toBeInTheDocument();
  });
});

describe('notifyMobileEditNotAvailable', () => {
  it('emits a warning toast explaining dashboard editing is unavailable on small screens', () => {
    const emitSpy = jest.spyOn(appEvents, 'emit');

    notifyMobileEditNotAvailable();

    expect(emitSpy).toHaveBeenCalledWith(AppEvents.alertWarning, [
      'Dashboard editing is not available on small screens. Switch to a larger screen to continue.',
    ]);
  });
});

describe('redirectAwayFromMobileEdit', () => {
  it('warns and redirects to /dashboards', () => {
    const emitSpy = jest.spyOn(appEvents, 'emit');
    const replaceSpy = jest.spyOn(locationService, 'replace').mockImplementation(() => {});

    redirectAwayFromMobileEdit();

    expect(emitSpy).toHaveBeenCalledWith(AppEvents.alertWarning, [
      'Dashboard editing is not available on small screens. Switch to a larger screen to continue.',
    ]);
    expect(replaceSpy).toHaveBeenCalledWith('/dashboards');
  });
});
