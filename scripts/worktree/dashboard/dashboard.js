const REFRESH_MS = 5000;

function element(tag, { className, text, attributes } = {}, children = []) {
  const node = document.createElement(tag);
  if (className) {
    node.className = className;
  }
  if (text !== undefined) {
    node.textContent = text;
  }
  for (const [name, value] of Object.entries(attributes ?? {})) {
    node.setAttribute(name, value);
  }
  node.append(...children);
  return node;
}

function statusDot(up, label) {
  return element('span', { className: `dot ${up ? 'up' : 'down'}`, attributes: { title: label } });
}

function badge(kind) {
  return element('span', { className: `badge ${kind}`, text: kind });
}

function backendStatusLine(backend) {
  return element('p', {
    className: 'muted',
    text: `localhost:${backend.port} · ${backend.up ? 'running' : 'not running'}`,
  });
}

function buildStatusLine(worktree) {
  if (!worktree.built) {
    return element('p', { className: 'muted', text: 'Not built yet' });
  }
  const minutes = Math.max(0, Math.round((Date.now() - worktree.builtAt) / 60000));
  return element('p', { className: 'muted', text: minutes < 1 ? 'Built just now' : `Built ${minutes}m ago` });
}

function details(worktree) {
  if (worktree.description) {
    return element('p', { text: worktree.description });
  }
  if (worktree.commits.length) {
    return element(
      'ul',
      {},
      worktree.commits.map((subject) => element('li', { text: subject }))
    );
  }
  return element('p', { className: 'muted', text: 'No commits ahead of main.' });
}

function card(worktree) {
  return element(
    'a',
    {
      className: 'card',
      attributes: {
        href: `http://${encodeURIComponent(worktree.name)}.localhost`,
        target: '_blank',
        rel: 'noopener noreferrer',
      },
    },
    [
      element('h2', {}, [
        statusDot(worktree.built, worktree.built ? 'frontend built' : 'frontend not built'),
        worktree.name,
        badge('frontend'),
      ]),
      element('p', { className: 'muted', text: worktree.branch || 'detached HEAD' }),
      buildStatusLine(worktree),
      details(worktree),
    ]
  );
}

function backendCard(backend) {
  return element('div', { className: 'card static' }, [
    element('h2', {}, [
      statusDot(backend.up, backend.up ? 'backend running' : 'backend not running'),
      backend.name,
      badge('backend'),
    ]),
    element('p', { className: 'muted', text: backend.branch || 'branch unknown' }),
    backendStatusLine(backend),
    element('p', { className: 'muted', text: backend.path }),
  ]);
}

function render(data) {
  document.getElementById('backend').replaceChildren(backendCard(data.backend));
  document
    .getElementById('grid')
    .replaceChildren(
      ...(data.worktrees.length
        ? data.worktrees.map(card)
        : [element('p', { className: 'muted', text: 'No worktrees registered. Run mise run worktree:frontend.' })])
    );
}

async function refresh() {
  try {
    const response = await fetch('/api/worktrees', { cache: 'no-store' });
    render(await response.json());
  } catch {
    document
      .getElementById('backend')
      .replaceChildren(element('p', { className: 'muted', text: 'Dashboard server is not reachable. Retrying…' }));
  }
}

refresh();
setInterval(refresh, REFRESH_MS);
