// Dashboard page: sign-in, summary, live feed (ADR 0021, ADR 0022, ADR 0023).
import { ApiError, fetchSummary, signIn, signOut } from './api.js';
import './commit-feed.js';
import { formatNumber, repoLabel } from './format.js';

/** Summary reloads after live commits are grouped: at most one every few seconds. */
const RELOAD_AFTER_COMMIT_MS = 3000;

/** @param {string} name */
const ref = (name) => /** @type {HTMLElement} */ (document.querySelector(`[data-ref="${name}"]`));

const filters = /** @type {HTMLFormElement} */ (ref('filters'));
const feed = /** @type {import('./commit-feed.js').CommitFeed} */ (ref('feed'));
const params = new URLSearchParams(location.search);
const state = {
  days: params.get('days') === '30' ? 30 : 7,
  source: params.get('source') ?? ''
};
/** @type {ReturnType<typeof setTimeout> | undefined} */
let reloadTimer;

/** @param {boolean} signedIn */
function showSignedIn(signedIn) {
  ref('sign-in').hidden = signedIn;
  ref('main').hidden = !signedIn;
  filters.hidden = !signedIn;
  ref('sign-out').hidden = !signedIn;
  if (!signedIn) {
    feed.disconnect();
    setLive('idle');
    /** @type {HTMLInputElement} */ (document.getElementById('token')).focus();
  }
}

/** @param {'idle' | 'live' | 'reconnecting' | 'closed' | 'loading'} live */
function setLive(live) {
  const el = ref('live');
  el.dataset.state = live;
  el.textContent = {
    idle: '',
    loading: 'Loading…',
    live: 'Live',
    reconnecting: 'Reconnecting…',
    closed: 'Updates paused'
  }[live];
}

async function load() {
  try {
    const summary = await fetchSummary(state.days, state.source);
    showSignedIn(true);
    render(summary);
    return true;
  } catch (err) {
    if (err instanceof ApiError && (err.status === 401 || err.status === 403)) {
      showSignedIn(false);
      return false;
    }
    setLive('closed');
    console.error(err);
    return false;
  }
}

/** @param {import('./api.js').Summary} s */
function render(s) {
  ref('tenant').textContent = s.tenant;
  document.title = `Findings · ${s.tenant}`;
  const { passed, warned, rejected } = s.outcomes;
  ref('total').textContent = formatNumber(passed + warned + rejected);
  ref('passed').textContent = formatNumber(passed);
  ref('warned').textContent = formatNumber(warned);
  ref('rejected').textContent = formatNumber(rejected);

  const sources = /** @type {HTMLSelectElement} */ (filters.elements.namedItem('source'));
  const known = new Set([...s.sources, state.source].filter(Boolean));
  sources.replaceChildren(
    new Option('All sources', ''),
    ...[...known].sort((a, b) => a.localeCompare(b)).map((name) => new Option(name, name))
  );
  sources.value = state.source;
  /** @type {HTMLSelectElement} */ (filters.elements.namedItem('days')).value = String(state.days);

  const top = Math.max(1, ...s.rules.map((r) => r.warn + r.error));
  fillTable(
    'rules',
    s.rules.map((r) => [r.rule, r.warn, r.error, bar((r.warn + r.error) / top)])
  );
  fillTable(
    'repos',
    s.repos.map((r) => [repoLabel(r.repo), r.commits, r.warned, r.rejected])
  );
  feed.show(s.recent);
  ref('feed-empty').hidden = s.recent.length > 0;
}

/** @param {number} share between 0 and 1 */
function bar(share) {
  const el = document.createElement('span');
  el.className = 'bar';
  // CSSOM, not a style attribute: allowed by the Content-Security-Policy.
  el.style.setProperty('--share', String(share));
  return el;
}

/**
 * @param {'rules' | 'repos'} name
 * @param {(string | number | HTMLElement)[][]} rows
 */
function fillTable(name, rows) {
  ref(name).replaceChildren(
    ...rows.map((cells) => {
      const tr = document.createElement('tr');
      cells.forEach((cell, i) => {
        const td = document.createElement(i === 0 ? 'th' : 'td');
        if (i === 0) td.scope = 'row';
        if (typeof cell === 'number') {
          td.className = 'num';
          td.textContent = formatNumber(cell);
        } else if (typeof cell === 'string') {
          td.textContent = cell;
          td.title = cell; // the full text when it is cut short
        } else {
          td.append(cell);
        }
        tr.append(td);
      });
      return tr;
    })
  );
  ref(`${name}-empty`).hidden = rows.length > 0;
}

async function start() {
  setLive('loading');
  if (await load()) feed.connect(state.source);
}

function remember() {
  const query = new URLSearchParams({ days: String(state.days) });
  if (state.source) query.set('source', state.source);
  history.replaceState(null, '', `?${query}`);
}

filters.addEventListener('change', () => {
  const data = new FormData(filters);
  state.days = data.get('days') === '30' ? 30 : 7;
  state.source = String(data.get('source') ?? '');
  remember();
  void start();
});

feed.addEventListener('statechange', (e) => {
  const live = /** @type {CustomEvent<'live' | 'reconnecting' | 'closed'>} */ (e).detail;
  setLive(live);
  // A stream closed by the server may mean the session ended.
  if (live === 'closed') void load();
});
feed.addEventListener('resync', () => void load());
feed.addEventListener('commit', () => {
  ref('feed-empty').hidden = true;
  clearTimeout(reloadTimer);
  reloadTimer = setTimeout(() => void load(), RELOAD_AFTER_COMMIT_MS);
});

ref('sign-in-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const form = /** @type {HTMLFormElement} */ (e.currentTarget);
  const token = String(new FormData(form).get('token') ?? '').trim();
  const error = ref('sign-in-error');
  error.textContent = '';
  try {
    await signIn(token);
    form.reset();
    await start();
    ref('main').focus();
  } catch (err) {
    error.textContent =
      err instanceof ApiError && err.status === 403
        ? 'This token cannot read this tenant: it needs the reports:read scope and this tenant.'
        : err instanceof ApiError && err.status === 401
          ? 'Token not valid: it may be expired, revoked or incomplete.'
          : 'Sign-in failed, try again.';
  }
});

ref('sign-out').addEventListener('click', async () => {
  await signOut();
  showSignedIn(false);
});

void start();
