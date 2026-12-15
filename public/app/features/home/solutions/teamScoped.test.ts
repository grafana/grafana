import { teamScoped } from './teamScoped';
import { stubDatasource, stubSolution } from './test-utils';
import { type SolutionOffer } from './types';

const offer: SolutionOffer = {
  availability: 'enable',
  description: 'See cluster health in one view.',
  cta: { label: 'Enable', href: '/plugins/grafana-k8s-app/', action: 'enable' },
};

describe('teamScoped', () => {
  it('has no datasource, without asking the solution for one, while the owners own none of it', async () => {
    const datasource = jest.fn(async () => stubDatasource);
    const solution = teamScoped(
      stubSolution('kubernetes', { datasource, signal: async () => 'active' }),
      async () => false
    );

    await expect(solution.datasource()).resolves.toBeNull();
    expect(datasource).not.toHaveBeenCalled();
    // The stack has the data all the same: only this viewer's card is left out.
    await expect(solution.signal()).resolves.toBe('active');
  });

  it("has the solution's datasource once the owners own some of it", async () => {
    const solution = teamScoped(
      stubSolution('kubernetes', { datasource: async () => stubDatasource }),
      async () => true
    );

    await expect(solution.datasource()).resolves.toBe(stubDatasource);
  });

  it('rejects when what the owners own cannot be read, so no card is no proof that they own none', async () => {
    const solution = teamScoped(stubSolution('kubernetes', { datasource: async () => stubDatasource }), async () =>
      Promise.reject(new Error('graph down'))
    );

    await expect(solution.datasource()).rejects.toThrow('graph down');
  });

  it('never offers the solution for setup', async () => {
    const solution = teamScoped(stubSolution('kubernetes', { offer: async () => offer }), async () => true);

    await expect(solution.offer()).resolves.toBeNull();
  });
});
