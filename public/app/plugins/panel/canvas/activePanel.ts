import { ReplaySubject } from 'rxjs';

import { type SelectionAction } from './CanvasPanel';

export const activePanelSubject = new ReplaySubject<SelectionAction>(1);
