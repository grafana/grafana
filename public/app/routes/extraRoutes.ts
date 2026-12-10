import { type RouteDescriptor } from '../core/navigation/types';

// Routes added by the extensions. Kept in its own module so that registering them does not load the whole route table.
export const extraRoutes: RouteDescriptor[] = [];
