// The reports page's periods, words and issues. No elements here, so that test/unit/reports_page.bats can
// run this file in Node. Days and weeks are in UTC, as in hopper report slow.
'use strict';

const REPORT_VERSION = 1; // of hopper report slow --json
const DAY_MS = 86400000;
const ISSUE_ITEMS = 10;
const ISSUE_TRAINS = 5;
const ISSUE_URL_MAX = 7000; // GitHub refuses an address of about 8,000 characters

// What each cause is called, and what an item waited for.
const CAUSES = {
  train: ['Waiting for a train', 'Items were In review, and no train had been assembled with them.'],
  stopped: ['Departures stopped', 'No train could leave, so items waited until departures started again.'],
  review: ['Train review, before CI', 'A train was assembled, and had not got to its CI.'],
  ci: ['Train CI, until the merge', 'A train was in its CI, and had not merged.'],
  deploy: ['Merge, deploy and verify', 'A train had merged, and had not shipped.'],
  rework: ['Rework after a bump or revert', 'Items were sent back, and were not In review again.'],
  owner: ['Waiting for the owner', 'Items were parked until the owner answered.'],
  limit: ['Usage limits', 'A usage limit held up a session or a reviewer.'],
};
const causeTitle = (name) => (Object.hasOwn(CAUSES, name) ? CAUSES[name][0] : name);

// The reasons that docs/conductor.md names. A reason is free text in the log, so in an issue, which may be
// public, any other one is only counted.
const REASONS = new Set(['conflict', 'ci', 'train-tests', 'train-ci', 'review', 'conductor', 'question', 'audits', 'limit',
  'owner-step', 'not-ready', 'duplicate', 'exclusion', 'car-changed', 'base-moved', 'no-cars', 'base-broken', 'settings-changed',
  'manual', 'deploy', 'verification', 'checks', 'checks-unproven', 'by-hand', 'owner-revert', 'redeploy-refused', 'train-failed',
  'push-check-slow',
  'reverted', 'reverted by hand', 'not recorded', 'session paused']);

// ---- Periods ----

const isoDay = (ms) => new Date(ms).toISOString().slice(0, 10);
const dayOf = (ms) => Math.floor(ms / DAY_MS) * DAY_MS;
const mondayOf = (ms) => dayOf(ms) - ((new Date(ms).getUTCDay() + 6) % 7) * DAY_MS;
const startOf = (by, ms) => (by === 'day' ? dayOf(ms) : mondayOf(ms));
const lengthOf = (by) => (by === 'day' ? DAY_MS : 7 * DAY_MS);

function parseDay(text) {
  const ms = /^\d{4}-\d\d-\d\d$/.test(text) ? Date.parse(`${text}T00:00:00Z`) : NaN;
  return Number.isNaN(ms) || isoDay(ms) !== text ? null : ms; // 02-31 would become a day in March
}

// What an address asks for: {by, start, repo, current, problem}. `current` is the start of the period that
// is going on, and `problem` a sentence, or empty.
function viewOf(search, now) {
  const asked = new URLSearchParams(search);
  const by = asked.get('by') === 'day' ? 'day' : 'week';
  const current = startOf(by, now);
  const view = { by, start: current, repo: asked.get('repo') || '', current, problem: '' };
  if (!['day', 'week', null].includes(asked.get('by'))) return { ...view, problem: 'A report is by day or by week.' };
  if (!asked.has('start')) return view;
  const day = parseDay(asked.get('start'));
  if (day === null) return { ...view, problem: 'That start is not a date like 2026-12-07.' };
  if (startOf(by, day) > current) return { ...view, problem: `That ${by} hasn't begun yet.` };
  return { ...view, start: startOf(by, day) };
}

// The page's address for a view with some things changed. The period that is going on has no start, so a
// bookmark of it stays current.
function addressOf(view, change = {}) {
  const to = { ...view, ...change };
  const by = new URLSearchParams();
  if (to.by === 'day') by.set('by', 'day');
  if (to.start !== to.current) by.set('start', isoDay(to.start));
  if (to.repo) by.set('repo', to.repo);
  return by.size > 0 ? `/reports?${by}` : '/reports';
}

const earlierView = (view) => addressOf(view, { start: view.start - lengthOf(view.by) });
const laterView = (view) => (view.start < view.current ? addressOf(view, { start: view.start + lengthOf(view.by) }) : null);
// The same time by day or by week; the current one stays the current one.
function switched(view, by, now) {
  const current = startOf(by, now);
  return addressOf(view, { by, current, start: view.start === view.current ? current : startOf(by, view.start) });
}

function dataAddress(view, repo, issues) {
  const ask = new URLSearchParams({ from: isoDay(view.start), to: isoDay(view.start + lengthOf(view.by) - DAY_MS) });
  if (repo) ask.set('repo', repo);
  if (issues) ask.set('issues', '1');
  return `/report.json?${ask}`;
}

const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
function dateWords(ms, year = true) {
  const at = new Date(ms);
  return `${at.getUTCDate()} ${MONTHS[at.getUTCMonth()]}${year ? ` ${at.getUTCFullYear()}` : ''}`;
}
function periodWords({ by, start }) {
  if (by === 'day') return dateWords(start);
  const end = start + 6 * DAY_MS;
  return `${dateWords(start, new Date(start).getUTCFullYear() !== new Date(end).getUTCFullYear())} to ${dateWords(end)}`;
}

// ---- Words ----

const hoursWords = (n) => `${n.toFixed(1)} h`;
const timesWords = (n) => (n === 1 ? 'once' : `${n} times`);
// Whether the report's period wasn't over when hopper read the log. Not from the page's clock: a page can
// stay open past the period's end, and then reads a report of all of it.
const isPartial = (report) => report.periods.at(-1).partial;

// A cause beside the period before: {text, tone}.
function compared(report, name, view) {
  const cause = report.causes.find((c) => c.cause === name);
  const before = report.previous.causes.find((c) => c.cause === name);
  if (!report.previous.covered || !before) return { text: 'Nothing to compare with: the log began later.', tone: 'muted' };
  const than = isPartial(report) ? `the same part of the ${view.by} before` : `the ${view.by} before`;
  const more = Math.round((cause.item_hours - before.item_hours) * 10) / 10;
  if (more === 0) return { text: `The same as ${than}`, tone: 'muted' };
  const share = before.item_hours > 0 ? ` (${more > 0 ? '+' : '−'}${Math.round((100 * Math.abs(more)) / before.item_hours)}%)` : '';
  return more > 0
    ? { text: `Worse: ${hoursWords(more)} more than ${than}${share}`, tone: 'stop' }
    : { text: `Better: ${hoursWords(-more)} less than ${than}${share}`, tone: 'go' };
}

const totalHours = (byCause) => Object.values(byCause).reduce((sum, n) => sum + n, 0);

// A period of the trend: its hours and its collision rate, each null when there is nothing to show, and a note.
function trendRow(one, by) {
  const hours = totalHours(one.item_hours);
  const nothing = one.events === 0 && hours === 0;
  let note = '';
  if (!one.covered && nothing) note = 'before the log';
  else if (one.events === 0) note = 'nothing recorded';
  else if (!one.covered) note = `the log began during this ${by}`;
  else if (one.partial) note = 'not over yet';
  return { hours: nothing ? null : hours, rate: one.events === 0 ? null : one.collisions.rate, note };
}

// ---- An issue from a cause ----

// Keep the same form as the marker in cli/internal/events/report.go, which finds the issue again by it.
// test/fixtures/report-markers.txt has examples for both.
const issueMarker = (cause, view) => `Made from hopper report slow, cause ${cause}, ${view.by === 'day' ? 'day' : 'week of'} ${isoDay(view.start)}.`;

// The reasons with only known names; the hours of the others are together.
function knownReasons(reasons) {
  const known = reasons.filter((r) => REASONS.has(r.reason));
  const rest = reasons.filter((r) => !REASONS.has(r.reason));
  if (rest.length > 0) {
    const sum = (key) => rest.reduce((n, r) => n + r[key], 0);
    known.push({ reason: 'other', item_hours: sum('item_hours'), times: sum('times') });
  }
  return known;
}

// The address of GitHub's new-issue page, filled in from the report of one repo. The repo may be public, so
// the text names only its own issues, PRs and trains. Those of other repos, and sessions, are only counted.
function issueAddress(report, name, view, github) {
  const { repo } = report;
  const cause = report.causes.find((c) => c.cause === name);
  const own = (ref) => {
    const [where, number, ...more] = String(ref).split('#');
    return where.toLowerCase() === repo.toLowerCase() && /^\d+$/.test(number || '') && more.length === 0 ? `#${number}` : null;
  };
  const period = view.by === 'day' ? isoDay(view.start) : `week of ${isoDay(view.start)}`;
  const mine = cause.items.filter((it) => own(it.item) && (it.item_hours > 0 || it.open));
  const sessions = cause.items.filter((it) => !String(it.item).includes('#')).length;
  const elsewhere = cause.items.filter((it) => String(it.item).includes('#') && !own(it.item)).length;
  const trains = cause.trains.filter((t) => t.repo.toLowerCase() === repo.toLowerCase() && /^\d{8}-\d+$/.test(t.train)).slice(0, ISSUE_TRAINS);
  const text = (shown) => {
    const rest = [[mine.length - shown, 'more in this repo'], [elsewhere, 'in other repos'], [sessions, sessions === 1 ? 'session' : 'sessions']]
      .filter(([n]) => n > 0).map(([n, what]) => `- ${n} ${what}`);
    const section = (title, lines) => (lines.length > 0 ? [`## ${title}`, '', ...lines, ''] : []);
    return [
      `**${causeTitle(name)}** cost ${cause.item_hours.toFixed(1)} item-hours, ${timesWords(cause.times)}, in the ${view.by === 'day' ? 'day' : 'week'} from ${isoDay(view.start)} (UTC). ${CAUSES[name][1]}`,
      '', `- ${compared(report, name, view).text}`,
      `- Time on the clock, however many waited: ${hoursWords(cause.clock_hours)}`,
      ...(isPartial(report) ? [`- The ${view.by} wasn't over when this was written.`] : []), '',
      ...section('Why', knownReasons(cause.reasons).map((r) => `- ${r.reason}: ${hoursWords(r.item_hours)}, ${timesWords(r.times)}`)),
      ...section('What waited', [...mine.slice(0, shown).map((it) => `- ${own(it.item)}: ${hoursWords(it.item_hours)}${it.open ? ', and still open' : ''}`), ...rest]),
      ...section('Trains', trains.map((t) => `- ${t.train}${own(t.pr) ? ` (${own(t.pr)})` : ''}: ${hoursWords(t.item_hours)}`)),
      '## What to change', '', '(Say here what a lane should do about it.)', '',
      `To queue this issue, with its own number for N: \`hopper add ${repo}#N\`, then \`hopper queue add ${repo}#N\`.`, '',
      issueMarker(name, view), '',
    ].join('\n');
  };
  const title = `Slowdown: ${causeTitle(name).toLowerCase()}, ${cause.item_hours.toFixed(1)} item-hours (${period})`;
  for (let shown = Math.min(ISSUE_ITEMS, mine.length); ; shown--) {
    const url = `${github}/${repo}/issues/new?title=${encodeURIComponent(title)}&body=${encodeURIComponent(text(shown))}`;
    if (url.length <= ISSUE_URL_MAX || shown === 0) return url;
  }
}
