import { Trans } from '@grafana/i18n';
import { Button, LinkButton, Stack } from '@grafana/ui';

import { openNotebookInSidePanel } from './sidePanelEvents';

interface Props {
  uid: string;
  /** The notebook page, for Open. */
  href: string;
}

/**
 * The success toast's actions after Add to notebook. Open in sidebar is the main one: it keeps the
 * dashboard in view and always opens the notebook the panel went into. Open leaves for the full page,
 * the less common choice, so it is a text-style button.
 */
export function AddedToNotebookToastActions({ uid, href }: Props) {
  return (
    <Stack direction="row" gap={1} alignItems="center">
      <LinkButton href={href} variant="secondary" fill="text" size="sm">
        <Trans i18nKey="notebooks.add-panel.toast-open">Open</Trans>
      </LinkButton>
      <Button size="sm" variant="secondary" onClick={() => openNotebookInSidePanel(uid)}>
        <Trans i18nKey="notebooks.add-panel.toast-open-in-sidebar">Open in sidebar</Trans>
      </Button>
    </Stack>
  );
}
