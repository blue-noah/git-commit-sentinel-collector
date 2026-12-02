// Synthetic events for the load test (ADR 0020): always-new event_ids,
// emails loadtest-<n>@example.invalid, one token per virtual user.
"use strict";

const crypto = require("node:crypto");

function uuidv7() {
  const b = crypto.randomBytes(16);
  const ms = BigInt(Date.now());
  for (let i = 0; i < 6; i++) b[i] = Number((ms >> BigInt(8 * (5 - i))) & 0xffn);
  b[6] = (b[6] & 0x0f) | 0x70;
  b[8] = (b[8] & 0x3f) | 0x80;
  const h = b.toString("hex");
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

function event(n) {
  return {
    schema_version: 1,
    event_id: uuidv7(),
    ts: new Date().toISOString(),
    actor: { email: `loadtest-${n}@example.invalid`, installation_id: uuidv7() },
    repo: { kind: "remote", host: "loadtest.invalid", path: `loadtest/repo-${n % 50}` },
    result: { outcome: n % 3 === 0 ? "warned" : "passed", findings: n % 3 === 0 ? [{ rule: "subject-max-length", level: "warn" }] : [] },
    tool: { name: "git-commit-sentinel", version: "0.0.0-loadtest" },
    environment: { git_version: "2.52.0", os: "linux", arch: "amd64" },
  };
}

const tokens = (process.env.LOADTEST_TOKENS || "").split(",").filter(Boolean);
let counter = 0;

function pickToken(context, _events, done) {
  if (tokens.length === 0) return done(new Error("LOADTEST_TOKENS is empty"));
  context.vars.token = tokens[counter++ % tokens.length];
  done();
}

function batch(size) {
  return (requestParams, context, _ee, next) => {
    const events = Array.from({ length: size }, () => event(counter++));
    context.vars.lastBatch = events;
    requestParams.json = events;
    next();
  };
}

function repeatLastBatch(requestParams, context, _ee, next) {
  requestParams.json = context.vars.lastBatch;
  next();
}

module.exports = { pickToken, smallBatch: batch(5), largeBatch: batch(500), repeatLastBatch };
