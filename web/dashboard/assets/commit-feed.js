// <commit-feed>: the latest commits, kept up to date over Server-Sent Events (ADR 0021).
//
// Events it dispatches:
//   statechange  detail: 'live' | 'reconnecting' | 'closed'
//   commit       detail: the new commit
//   resync       updates may have been missed: read the summary again
import { streamURL } from './api.js';
import { formatShortTime, formatTime, outcomeLabel, repoLabel } from './format.js';

const MAX_ROWS = 50;
const RECONNECT_MS = 5000;

export class CommitFeed extends HTMLElement {
  /** @type {EventSource | null} */
  #source = null;
  /** @type {ReturnType<typeof setTimeout> | undefined} */
  #retry;
  #url = '';
  #everOpen = false;

  get #list() {
    return /** @type {HTMLOListElement} */ (this.querySelector('ol'));
  }

  /** @param {import('./api.js').Commit[]} commits newest first */
  show(commits) {
    this.#list.replaceChildren(...commits.map((c) => row(c)));
  }

  /** @param {string} source tool.name to follow, empty for all */
  connect(source) {
    this.disconnect();
    this.#url = streamURL(source);
    this.#everOpen = false;
    this.#open();
  }

  disconnect() {
    clearTimeout(this.#retry);
    this.#source?.close();
    this.#source = null;
  }

  disconnectedCallback() {
    this.disconnect();
  }

  #open() {
    const es = new EventSource(this.#url);
    this.#source = es;
    es.addEventListener('open', () => {
      // After a reconnection, commits sent meanwhile are lost.
      if (this.#everOpen) this.#emit('resync');
      this.#everOpen = true;
      this.#emit('statechange', 'live');
    });
    es.addEventListener('commit', (e) => {
      const commit = JSON.parse(/** @type {MessageEvent} */ (e).data);
      this.#prepend(commit);
      this.#emit('commit', commit);
    });
    es.addEventListener('resync', () => this.#emit('resync'));
    es.addEventListener('error', () => {
      if (es.readyState === EventSource.CONNECTING) {
        this.#emit('statechange', 'reconnecting');
        return;
      }
      // Closed for good (an HTTP error, e.g. the session expired): retry later,
      // and let the page check the session.
      this.disconnect();
      this.#emit('statechange', 'closed');
      this.#retry = setTimeout(() => this.#open(), RECONNECT_MS);
    });
  }

  /** @param {import('./api.js').Commit} commit */
  #prepend(commit) {
    const item = row(commit);
    item.classList.add('new');
    this.#list.prepend(item);
    while (this.#list.children.length > MAX_ROWS) this.#list.lastElementChild?.remove();
  }

  /** @param {string} type @param {unknown} [detail] */
  #emit(type, detail) {
    this.dispatchEvent(new CustomEvent(type, { detail }));
  }
}

/** @param {import('./api.js').Commit} commit */
function row(commit) {
  const template = /** @type {HTMLTemplateElement} */ (document.getElementById('commit-row'));
  const item = /** @type {HTMLLIElement} */ (
    /** @type {DocumentFragment} */ (template.content.cloneNode(true)).firstElementChild
  );
  item.dataset.outcome = commit.outcome;
  const field = (/** @type {string} */ selector) =>
    /** @type {HTMLElement} */ (item.querySelector(selector));
  field('.outcome').textContent = outcomeLabel(commit.outcome);
  const repo = field('.repo');
  repo.textContent = repoLabel(commit.repo);
  repo.title = repo.textContent; // the full name when it is cut short
  const time = /** @type {HTMLTimeElement} */ (field('time'));
  time.dateTime = commit.ts;
  time.textContent = formatShortTime(commit.ts);
  time.title = formatTime(commit.ts);
  const source = field('.source');
  source.textContent = commit.source;
  source.title = `${commit.source} ${commit.tool_version}`;
  field('.findings').replaceChildren(
    ...commit.findings.map((f) => {
      const li = document.createElement('li');
      li.dataset.level = f.level;
      li.textContent = f.rule;
      li.title = `${f.rule}: ${f.level}`;
      // The level is also shown by the colour; say it for screen readers too.
      const level = document.createElement('span');
      level.className = 'visually-hidden';
      level.textContent = ` (${f.level})`;
      li.append(level);
      return li;
    })
  );
  return item;
}

customElements.define('commit-feed', CommitFeed);
