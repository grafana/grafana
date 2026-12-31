import { reportRemovalUsage, setRemovalUsageReporter } from './removalUsage';

afterEach(() => {
  setRemovalUsageReporter(undefined);
});

it('isolates plugin calls from removal usage reporter failures', () => {
  const reporter = jest.fn(() => {
    throw new Error('Telemetry unavailable');
  });
  setRemovalUsageReporter(reporter);

  expect(() => reportRemovalUsage('preparePlotFrame')).not.toThrow();
  expect(reporter).toHaveBeenCalledTimes(1);
});
