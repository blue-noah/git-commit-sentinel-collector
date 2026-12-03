// Text shown for API values. Everything is set with textContent, never as HTML.

const numbers = new Intl.NumberFormat();
const times = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });

/** @param {number} n */
export const formatNumber = (n) => numbers.format(n);

/** @param {string} iso */
export const formatTime = (iso) => times.format(new Date(iso));

/** @param {import('./api.js').Repo} repo */
export function repoLabel(repo) {
  switch (repo.kind) {
    case 'remote':
      return `${repo.host}/${repo.path}`;
    case 'personal':
      return 'Personal repositories';
    default:
      return 'Local repositories';
  }
}

/** @type {Record<string, string>} */
const outcomeLabels = { passed: 'Passed', warned: 'Warned', rejected: 'Rejected' };

/** @param {string} outcome */
export const outcomeLabel = (outcome) => outcomeLabels[outcome] ?? outcome;
