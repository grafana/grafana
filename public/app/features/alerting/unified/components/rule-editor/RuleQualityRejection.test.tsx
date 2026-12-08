import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom-v5-compat';

import { RuleQualityRejectionAlert } from './RuleQualityRejection';

describe('RuleQualityRejectionAlert', () => {
  it('links existing rules, lists missing fields and links the policy settings', () => {
    render(
      <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
        <RuleQualityRejectionAlert
          rejection={{
            message: '2 of 2 alert rules do not meet an alert rule quality policy',
            details: [
              {
                ruleUID: 'abc',
                folderUID: 'f1',
                group: 'g',
                title: 'Existing rule',
                missingFields: [
                  {
                    field: 'annotations.summary',
                    policies: [
                      { name: 'Platform', uid: 'ee3f9a2c' },
                      { name: 'default', uid: 'default' },
                    ],
                  },
                ],
              },
              {
                ruleUID: '',
                folderUID: 'f1',
                group: 'g',
                title: 'New rule',
                missingFields: [{ field: 'labels.team', policies: [{ name: 'default', uid: 'default' }] }],
              },
            ],
          }}
        />
      </MemoryRouter>
    );

    expect(screen.getByRole('link', { name: 'Existing rule' })).toHaveAttribute(
      'href',
      expect.stringContaining('/alerting/grafana/abc/view')
    );
    expect(screen.getByText('New rule')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'New rule' })).not.toBeInTheDocument();
    expect(screen.getByText('annotations.summary')).toBeInTheDocument();
    expect(screen.getByText('labels.team')).toBeInTheDocument();
    expect(screen.getByText(/required by Platform, default/)).toBeInTheDocument();
    expect(screen.getAllByRole('link', { name: 'Open folder' })).toHaveLength(2);
    expect(screen.getByRole('link', { name: /policy settings/ })).toHaveAttribute(
      'href',
      expect.stringContaining('/alerting/admin/rule-quality')
    );
  });
});
