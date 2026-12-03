// The dashboard API (ADR 0021), on relative URLs so any reverse proxy prefix works.

/** @typedef {{ kind: 'remote' | 'personal' | 'local', host?: string, path?: string }} Repo */
/** @typedef {{ rule: string, level: 'warn' | 'error' }} Finding */
/**
 * @typedef {object} Commit
 * @property {string} id
 * @property {string} ts
 * @property {string} source
 * @property {string} tool_version
 * @property {Repo} repo
 * @property {'passed' | 'warned' | 'rejected'} outcome
 * @property {Finding[]} findings
 */
/**
 * @typedef {object} Summary
 * @property {string} tenant
 * @property {number} days
 * @property {string} source
 * @property {string[]} sources
 * @property {{ passed: number, warned: number, rejected: number }} outcomes
 * @property {{ rule: string, warn: number, error: number }[]} rules
 * @property {{ repo: Repo, commits: number, warned: number, rejected: number }[]} repos
 * @property {Commit[]} recent
 */

export class ApiError extends Error {
  /** @param {number} status @param {string} code */
  constructor(status, code) {
    super(`dashboard API: ${status} ${code}`);
    this.status = status;
    this.code = code;
  }
}

/** @param {Response} response */
async function failure(response) {
  let code = 'unknown';
  try {
    code = (await response.json()).error ?? code;
  } catch {
    // not JSON: a proxy error page
  }
  return new ApiError(response.status, code);
}

/**
 * @param {number} days
 * @param {string} source
 * @returns {Promise<Summary>}
 */
export async function fetchSummary(days, source) {
  const query = new URLSearchParams({ days: String(days) });
  if (source) query.set('source', source);
  const response = await fetch(`summary?${query}`, { credentials: 'same-origin' });
  if (!response.ok) throw await failure(response);
  return response.json();
}

/** @param {string} token */
export async function signIn(token) {
  const response = await fetch('login', {
    method: 'POST',
    body: new URLSearchParams({ token }),
    credentials: 'same-origin'
  });
  if (!response.ok) throw await failure(response);
}

export async function signOut() {
  await fetch('logout', { method: 'POST', credentials: 'same-origin' });
}

/** @param {string} source */
export function streamURL(source) {
  return source ? `stream?${new URLSearchParams({ source })}` : 'stream';
}
