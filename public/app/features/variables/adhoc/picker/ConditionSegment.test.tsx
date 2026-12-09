import { render, screen } from '@testing-library/react';

import { ConditionSegment } from './ConditionSegment';

describe('ConditionSegment', () => {
  it('renders the condition as non-label text without legacy form classes', () => {
    render(<ConditionSegment label="AND" />);

    const condition = screen.getByText('AND');
    expect(condition).toBeInTheDocument();
    expect(condition.tagName).toBe('SPAN');
    expect(condition).toHaveClass('query-keyword');
    expect(condition).not.toHaveClass('gf-form-label');
    expect(condition.parentElement).not.toHaveClass('gf-form');
  });
});
