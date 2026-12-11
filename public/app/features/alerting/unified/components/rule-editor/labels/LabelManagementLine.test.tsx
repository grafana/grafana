import { render, screen } from 'test/test-utils';

import { usePluginBridge } from '../../../hooks/usePluginBridge';

import { LabelManagementLine } from './LabelManagementLine';

jest.mock('../../../hooks/usePluginBridge');
const mockUsePluginBridge = jest.mocked(usePluginBridge);

describe('LabelManagementLine', () => {
  it('names Label management, with a link, where it is installed', () => {
    mockUsePluginBridge.mockReturnValue({ loading: false, installed: true });

    render(<LabelManagementLine />);

    expect(screen.getByText(/Need something else\? Curate the labels everyone picks from in/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Label management' })).toHaveAttribute(
      'href',
      expect.stringContaining('/a/grafana-labelmanagement-app')
    );
  });

  it('says nothing where Label management is not installed', () => {
    mockUsePluginBridge.mockReturnValue({ loading: false, installed: false });

    const { container } = render(<LabelManagementLine />);

    expect(container).toBeEmptyDOMElement();
  });
});
