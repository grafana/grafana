import { screen, userEvent } from 'test/test-utils';

/** Clicks the Clone button for the only listed rule, once its "Deleted by" name has resolved. */
export async function confirmClone(deletedByName: string) {
  await screen.findByText(deletedByName);
  await userEvent.click(screen.getByRole('button', { name: 'Clone' }));
}
