import { render, screen } from 'test/test-utils';

import { contextSrv } from 'app/core/services/context_srv';

import { MegaMenuItemText, type Props } from './MegaMenuItemText';

const renderItemText = (props: Partial<Props> = {}) =>
  render(
    <MegaMenuItemText url="/explore" itemName="Explore & Test" onPin={() => {}} isPinned={false} {...props}>
      <span>Explore & Test</span>
    </MegaMenuItemText>
  );

describe('MegaMenuItemText', () => {
  beforeEach(() => {
    contextSrv.isSignedIn = true;
  });

  afterEach(() => {
    contextSrv.isSignedIn = false;
  });

  it('uses an unescaped bookmark tooltip and the bookmark icon', async () => {
    const onPin = jest.fn();
    const { user } = renderItemText({ onPin });
    const button = screen.getByLabelText('Bookmark Explore & Test');
    expect(screen.getByTestId('icon-bookmark')).toBeInTheDocument();
    await user.hover(button);
    expect(await screen.findByRole('tooltip')).toHaveTextContent('Bookmark Explore & Test');
    await user.click(button);
    expect(onPin).toHaveBeenCalledWith('/explore');
  });

  it('keeps the pin control reachable from the link by keyboard', async () => {
    const onPin = jest.fn();
    const { user } = renderItemText({ onPin });
    await user.tab();
    expect(screen.getByRole('link')).toHaveFocus();
    await user.tab();
    expect(screen.getByLabelText('Bookmark Explore & Test')).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(onPin).toHaveBeenCalledWith('/explore');
  });

  it('keeps anonymous navigation available without pin controls', () => {
    contextSrv.isSignedIn = false;
    renderItemText();
    expect(screen.getByRole('link')).toHaveAttribute('href', '/explore');
    expect(screen.queryByLabelText('Bookmark Explore & Test')).not.toBeInTheDocument();
  });
});
