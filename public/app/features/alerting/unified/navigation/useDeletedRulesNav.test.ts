import { useAlertRulesNav } from './useAlertRulesNav';
import { useDeletedRulesNav } from './useDeletedRulesNav';

// Mock useAlertRulesNav
jest.mock('./useAlertRulesNav', () => ({
  useAlertRulesNav: jest.fn(),
}));

const mockUseAlertRulesNav = useAlertRulesNav as jest.Mock;

describe('useDeletedRulesNav', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('should return the tabbed navigation from useAlertRulesNav', () => {
    const mockTabNav = {
      navId: 'alert-rules',
      pageNav: {
        id: 'alert-rules',
        text: 'Alert rules',
        children: [
          { id: 'alert-rules-list', text: 'Alert rules' },
          { id: 'alert-rules-recently-deleted', text: 'Recently deleted' },
        ],
      },
    };
    mockUseAlertRulesNav.mockReturnValue(mockTabNav);

    const result = useDeletedRulesNav();

    expect(result).toEqual(mockTabNav);
    expect(mockUseAlertRulesNav).toHaveBeenCalled();
  });
});
