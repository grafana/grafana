export const SOLUTION_IDS = ['kubernetes', 'metrics', 'logs', 'traces', 'synthetics'] as const;

/** The solutions whose card can be kept to what a team owns. The others report the whole stack. */
export const TEAM_SCOPED_SOLUTION_IDS: readonly string[] = ['kubernetes'] satisfies Array<
  (typeof SOLUTION_IDS)[number]
>;
