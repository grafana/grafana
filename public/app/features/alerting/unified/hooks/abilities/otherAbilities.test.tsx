import { act } from '@testing-library/react';
import { getWrapper, renderHook } from 'test/test-utils';

import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { AccessControlAction } from 'app/types/accessControl';

import { setupMswServer } from '../../mockApi';
import { grantPermissionsHelper } from '../../test/test-utils';
import { isAdmin } from '../../utils/environment';

import { isNotSupported } from './abilityUtils';
import {
  useEnrichmentAbilities,
  useEnrichmentAbility,
  useFolderBulkActionAbilities,
  useFolderBulkActionAbility,
} from './otherAbilities';
import { EnrichmentAction, FolderBulkAction, isInsufficientPermissions } from './types';

jest.mock('../../utils/environment', () => ({
  ...jest.requireActual('../../utils/environment'),
  isAdmin: jest.fn(),
}));

setupMswServer();

const wrapper = () => getWrapper({ renderWithRouter: true });

describe('otherAbilities — folder bulk action', () => {
  it('grants Pause and Delete to org admins', () => {
    jest.mocked(isAdmin).mockReturnValue(true);

    const { result } = renderHook(() => useFolderBulkActionAbilities(), { wrapper: wrapper() });

    expect(result.current[FolderBulkAction.Pause].granted).toBe(true);
    expect(result.current[FolderBulkAction.Delete].granted).toBe(true);
  });

  it('denies Pause and Delete to non-admins', () => {
    jest.mocked(isAdmin).mockReturnValue(false);

    const { result } = renderHook(() => useFolderBulkActionAbilities(), { wrapper: wrapper() });

    expect(result.current[FolderBulkAction.Pause].granted).toBe(false);
    expect(isInsufficientPermissions(result.current[FolderBulkAction.Pause])).toBe(true);
    expect(result.current[FolderBulkAction.Delete].granted).toBe(false);
    expect(isInsufficientPermissions(result.current[FolderBulkAction.Delete])).toBe(true);
  });

  it('returns the correct single-action slice via useFolderBulkActionAbility', () => {
    jest.mocked(isAdmin).mockReturnValue(true);

    const { result } = renderHook(() => useFolderBulkActionAbility(FolderBulkAction.Pause), { wrapper: wrapper() });

    expect(result.current.granted).toBe(true);
  });
});

describe('otherAbilities — enrichment', () => {
  beforeEach(() => setTestFlags({ [FlagKeys.AlertEnrichment]: true }));

  // The reset fires OpenFeature events while components are still mounted, so it needs act.
  afterEach(async () => {
    await act(async () => {
      setTestFlags();
    });
  });

  it('grants read and write to admin users when feature is enabled', () => {
    grantPermissionsHelper([]);
    jest.mocked(isAdmin).mockReturnValue(true);

    const { result } = renderHook(() => useEnrichmentAbilities(), { wrapper: wrapper() });

    expect(result.current[EnrichmentAction.Read].granted).toBe(true);
    expect(result.current[EnrichmentAction.Write].granted).toBe(true);
  });

  it('grants only read when user has enrichments:read permission', () => {
    jest.mocked(isAdmin).mockReturnValue(false);
    grantPermissionsHelper([AccessControlAction.AlertingEnrichmentsRead]);

    const { result } = renderHook(() => useEnrichmentAbilities(), { wrapper: wrapper() });

    expect(result.current[EnrichmentAction.Read].granted).toBe(true);
    expect(result.current[EnrichmentAction.Write].granted).toBe(false);
    expect(isInsufficientPermissions(result.current[EnrichmentAction.Write])).toBe(true);
  });

  it('grants only write when user has enrichments:write permission', () => {
    jest.mocked(isAdmin).mockReturnValue(false);
    grantPermissionsHelper([AccessControlAction.AlertingEnrichmentsWrite]);

    const { result } = renderHook(() => useEnrichmentAbilities(), { wrapper: wrapper() });

    expect(result.current[EnrichmentAction.Read].granted).toBe(false);
    expect(isInsufficientPermissions(result.current[EnrichmentAction.Read])).toBe(true);
    expect(result.current[EnrichmentAction.Write].granted).toBe(true);
  });

  it('grants both read and write when user has both permissions', () => {
    jest.mocked(isAdmin).mockReturnValue(false);
    grantPermissionsHelper([AccessControlAction.AlertingEnrichmentsRead, AccessControlAction.AlertingEnrichmentsWrite]);

    const { result } = renderHook(() => useEnrichmentAbilities(), { wrapper: wrapper() });

    expect(result.current[EnrichmentAction.Read].granted).toBe(true);
    expect(result.current[EnrichmentAction.Write].granted).toBe(true);
  });

  it('denies all when user is not admin and has no permissions', () => {
    jest.mocked(isAdmin).mockReturnValue(false);
    grantPermissionsHelper([]);

    const { result } = renderHook(() => useEnrichmentAbilities(), { wrapper: wrapper() });

    expect(result.current[EnrichmentAction.Read].granted).toBe(false);
    expect(isInsufficientPermissions(result.current[EnrichmentAction.Read])).toBe(true);
    expect(result.current[EnrichmentAction.Write].granted).toBe(false);
    expect(isInsufficientPermissions(result.current[EnrichmentAction.Write])).toBe(true);
  });

  it('returns correct ability for a single action via useEnrichmentAbility', () => {
    jest.mocked(isAdmin).mockReturnValue(false);
    grantPermissionsHelper([AccessControlAction.AlertingEnrichmentsRead]);

    const { result } = renderHook(() => useEnrichmentAbility(EnrichmentAction.Read), { wrapper: wrapper() });

    expect(result.current.granted).toBe(true);
  });

  it('reports NOT_SUPPORTED when feature toggle is disabled', () => {
    setTestFlags({ [FlagKeys.AlertEnrichment]: false });
    jest.mocked(isAdmin).mockReturnValue(true);
    grantPermissionsHelper([AccessControlAction.AlertingEnrichmentsRead, AccessControlAction.AlertingEnrichmentsWrite]);

    const { result } = renderHook(() => useEnrichmentAbilities(), { wrapper: wrapper() });

    expect(isNotSupported(result.current[EnrichmentAction.Read])).toBe(true);
    expect(isNotSupported(result.current[EnrichmentAction.Write])).toBe(true);
  });
});
