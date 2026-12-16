import { render, screen } from 'test/test-utils';

import { EmailIntegrationBannerComponent, addEmailIntegrationBanner } from './addEmailIntegrationBanner';

describe('EmailIntegrationBannerComponent', () => {
  afterEach(() => addEmailIntegrationBanner(null));

  it('renders nothing without a registered banner', () => {
    const { container } = render(<EmailIntegrationBannerComponent />);
    expect(container).toBeEmptyDOMElement();
  });

  it('renders the registered banner', () => {
    addEmailIntegrationBanner(() => <div>banner</div>);
    render(<EmailIntegrationBannerComponent />);
    expect(screen.getByText('banner')).toBeInTheDocument();
  });

  it('renders a fallback when the registered banner throws', () => {
    jest.spyOn(console, 'error').mockImplementation(() => {});
    addEmailIntegrationBanner(() => {
      throw new Error('boom');
    });
    render(<EmailIntegrationBannerComponent />);
    expect(screen.getByText('Email integration banner failed to load')).toBeInTheDocument();
  });
});
