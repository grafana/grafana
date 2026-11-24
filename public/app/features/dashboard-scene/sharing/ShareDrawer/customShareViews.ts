import type { SceneShareTabState, ShareView } from '../types';

type CustomShareViewType = { id: string; shareOption: new (...args: SceneShareTabState[]) => ShareView };

// Lives apart from ShareDrawer so that registering views does not load the drawer and everything it imports.
export const customShareViewOptions: CustomShareViewType[] = [];

export function addDashboardShareView(shareView: CustomShareViewType) {
  customShareViewOptions.push(shareView);
}
