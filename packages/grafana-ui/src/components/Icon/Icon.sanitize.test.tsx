import { render, waitFor } from '@testing-library/react';

import { Icon } from './Icon';

// Override the react-inlinesvg mock in jest setup.
jest.mock('react-inlinesvg', () => jest.requireActual('../../../../../node_modules/react-inlinesvg/dist/index.cjs'));

// Icon renders an empty placeholder <svg> when a loading an svg. Wait on the data-testid to make sure tests
// don't assert against the placeholder.
const getLoadedSvg = (container: HTMLElement) => container.querySelector('svg[data-testid]');

describe('Icon with name passed as string', () => {
  beforeEach(() => {
    jest.spyOn(window, 'fetch').mockResolvedValue(
      new Response('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M0 0h24v24H0z"/></svg>', {
        status: 200,
        headers: { 'content-type': 'image/svg+xml' },
      })
    );
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('should render a known icon by name', async () => {
    const { container } = render(<Icon name="grafana" />);

    await waitFor(() => {
      expect(getLoadedSvg(container)).toHaveAttribute('data-testid', 'icon-grafana');
    });
    expect(getLoadedSvg(container)?.querySelector('path')).toBeInTheDocument();
  });
});

describe('Icon with markup passed as the name', () => {
  beforeEach(() => {
    jest.spyOn(console, 'warn').mockImplementation(() => {});
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it.each([
    [
      'foreignObject + iframe srcdoc',
      '<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48"><foreignObject width="48" height="48"><iframe srcdoc="&lt;script&gt;alert(1)&lt;/script&gt;"></iframe></foreignObject></svg>',
    ],
    ['script element', '<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>'],
    [
      'inline event handler',
      '<svg xmlns="http://www.w3.org/2000/svg"><rect onload="alert(1)" onclick="alert(1)"/></svg>',
    ],
  ])('should not render executable content: %s', async (_label, markup) => {
    // @ts-expect-error - none of the markup matches against IconName union type.
    const { container } = render(<Icon name={markup} />);

    await waitFor(() => {
      expect(getLoadedSvg(container)).toBeInTheDocument();
    });

    expect(container.querySelector('iframe')).toBeNull();
    expect(container.querySelector('foreignObject')).toBeNull();
    expect(container.querySelector('script')).toBeNull();
    expect(container.querySelector('[onload], [onclick]')).toBeNull();
  });
});
