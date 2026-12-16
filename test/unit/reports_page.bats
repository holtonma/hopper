#!/usr/bin/env bats
# The reports page: its periods, words and issues (map/internal/page/report.js) and what it draws
# (reports.js), run in Node. Without Node these are skipped, except in CI, where a missing Node is a failure.

load '../helpers'

setup() {
  use_temp_home
  command -v node >/dev/null 2>&1 && return 0
  [ -z "${CI:-}" ] || fail "Node is not installed, and CI must run the reports page's tests."
  skip "Node is not installed; install it to test the reports page."
}

# A report for one repo, with a week of numbers. `weeks` is how many periods its trend has.
REPORT="
const CAUSE_NAMES = ['train', 'stopped', 'review', 'ci', 'deploy', 'rework', 'owner', 'limit'];
const byCause = (train) => Object.fromEntries(CAUSE_NAMES.map((name) => [name, name === 'train' ? train : 0]));
const cause = (name, more) => ({ cause: name, item_hours: 0, clock_hours: 0, times: 0, open: 0, reasons: [], items: [], repos: [], trains: [], ...more });
const waitedFor = (item, item_hours, more) => ({ item, item_hours, times: 1, reasons: [], open: false, ...more });
const short = (from, more) => ({ from: from + 'T00:00:00Z', to: '', partial: false, covered: true, events: 3, item_hours: byCause(5), collisions: { bumps: 1, in_review: 4, rate: 0.25 }, ...more });
const aReport = (causes, more) => ({ version: 1, repo: 'o/app', repos: ['o/app', 'o/web'], events: 9, biggest: Object.keys(causes),
  causes: CAUSE_NAMES.map((name) => cause(name, causes[name])),
  previous: { covered: true, causes: CAUSE_NAMES.map((name) => ({ cause: name, item_hours: name === 'train' ? 10 : 0 })) },
  periods: [short('2026-11-30'), short('2026-12-07')], issues: null, ...more });
"

words() { # the test's JavaScript on stdin, after report.js
  {
    cat "$REPO_ROOT/map/internal/page/report.js"
    printf '%s\n' "const assert = require('node:assert');" "$REPORT"
    cat
  } >"$BATS_TEST_TMPDIR/page.js"
  MARKERS="$REPO_ROOT/test/fixtures/report-markers.txt" DOCS="$REPO_ROOT/docs/conductor.md" TZ=America/New_York run node "$BATS_TEST_TMPDIR/page.js"
  [ "$status" -eq 0 ] || fail "$output"
}

browser() { # SEARCH: the test's JavaScript on stdin, after reports.js opened at that address. It is 2026-12-12, a Saturday
  {
    cat "$REPO_ROOT/test/fixtures/browser.js"
    printf '%s\n' "$REPORT" "globalThis.location = { search: '$1', port: '7811' };"
    cat "$REPO_ROOT/map/internal/page/"{dom,report,reports}.js
    printf '%s\n' "const anchors = (el) => el.all((c) => c.tag === 'a');" '(async () => {'
    cat
    printf '})().catch((err) => { console.error(err); process.exit(1); });\n'
  } >"$BATS_TEST_TMPDIR/page.js"
  TZ=America/New_York run node "$BATS_TEST_TMPDIR/page.js"
  [ "$status" -eq 0 ] || fail "$output"
}

@test "reports page: days and weeks, across months and years, in UTC" {
  words <<'JS'
const now = Date.parse('2027-01-02T02:00:00Z'); // a Saturday, and still Friday in New York
const at = (search) => viewOf(search, now);
const day = (search) => isoDay(at(search).start);
assert.equal(day(''), '2026-12-28');
assert.equal(day('?by=day'), '2027-01-02');
assert.equal(day('?start=2026-12-10'), '2026-12-07');
assert.equal(day('?start=2026-12-13'), '2026-12-07');
assert.equal(day('?by=day&start=2026-12-10'), '2026-12-10');
for (const bad of ['?start=2027-01-04', '?by=day&start=2027-01-03', '?start=2026-02-31', '?start=x', '?start=', '?by=month']) assert.notEqual(at(bad).problem, '', bad);
assert.equal(at('?start=2027-01-03').problem, ''); // Sunday of this week

assert.equal(addressOf(at('')), '/reports');
assert.equal(addressOf(at('?start=2026-12-28&by=week')), '/reports');
assert.equal(addressOf(at('?by=day&start=2026-12-10&repo=o/app')), '/reports?by=day&start=2026-12-10&repo=o%2Fapp');
assert.equal(earlierView(at('')), '/reports?start=2026-12-21');
assert.equal(earlierView(at('?by=day&start=2026-12-01')), '/reports?by=day&start=2026-11-30');
assert.equal(laterView(at('')), null);
assert.equal(laterView(at('?start=2026-12-21')), '/reports');
assert.equal(laterView(at('?start=2026-12-14&repo=o/a')), '/reports?start=2026-12-21&repo=o%2Fa');
assert.equal(switched(at(''), 'day', now), '/reports?by=day');
assert.equal(switched(at('?start=2026-12-07'), 'day', now), '/reports?by=day&start=2026-12-07');
assert.equal(switched(at('?by=day&start=2026-12-10'), 'week', now), '/reports?start=2026-12-07');
assert.equal(switched(at('?by=day'), 'week', now), '/reports');

assert.equal(periodWords(at('')), '28 December 2026 to 3 January 2027');
assert.equal(periodWords(at('?start=2026-12-07')), '7 December to 13 December 2026');
assert.equal(periodWords(at('?by=day')), '2 January 2027');
assert.equal(dataAddress(at(''), '', false), '/report.json?from=2026-12-28&to=2027-01-03');
assert.equal(dataAddress(at('?by=day'), 'o/app', true), '/report.json?from=2027-01-02&to=2027-01-02&repo=o%2Fapp&issues=1');
JS
}

@test "reports page: better or worse than before, and what the trend says of each period" {
  words <<'JS'
const now = Date.parse('2026-12-12T00:00:00Z');
const [past, current] = [viewOf('?start=2026-11-30', now), viewOf('', now)];
const said = (hours, view, more) => compared(aReport({ train: { item_hours: hours } }, { periods: [short('2026-12-07', { partial: view === current })], ...more }), 'train', view);
assert.deepEqual(said(14, past), { text: 'Worse: 4.0 h more than the week before (+40%)', tone: 'stop' });
assert.deepEqual(said(7.5, current), { text: 'Better: 2.5 h less than the same part of the week before (−25%)', tone: 'go' });
assert.deepEqual(said(10, past), { text: 'The same as the week before', tone: 'muted' });
assert.match(said(1, past, { previous: { covered: false, causes: [{ cause: 'train', item_hours: 0 }] } }).text, /the log began later/);
assert.deepEqual(compared(aReport({ ci: { item_hours: 2 } }), 'ci', viewOf('?by=day&start=2026-12-01', now)).text, 'Worse: 2.0 h more than the day before');

const row = (more) => trendRow(short('2026-12-07', more), 'week');
const none = { events: 0, item_hours: byCause(0), collisions: { bumps: 0, in_review: 0, rate: null } };
assert.deepEqual(row({}), { hours: 5, rate: 0.25, note: '' });
assert.deepEqual(row(none), { hours: null, rate: null, note: 'nothing recorded' });
assert.deepEqual(row({ ...none, covered: false }), { hours: null, rate: null, note: 'before the log' });
assert.deepEqual(row({ ...none, item_hours: byCause(24) }), { hours: 24, rate: null, note: 'nothing recorded' });
assert.deepEqual(row({ covered: false }), { hours: 5, rate: 0.25, note: 'the log began during this week' });
assert.equal(row({ partial: true }).note, 'not over yet');
JS
}

@test "reports page: an issue has the numbers, and nothing of another repo but a count" {
  words <<'JS'
const now = Date.parse('2026-12-20T00:00:00Z');
const items = [waitedFor('o/secret#5', 9), waitedFor('lane-9 of secret', 3), waitedFor('o/app-secret#3', 2),
  ...Array.from({ length: 13 }, (_, i) => waitedFor(`O/App#${i + 1}`, 2, { open: i === 0 }))];
const report = aReport({ owner: { item_hours: 40, clock_hours: 12.25, times: 16, items,
  reasons: [{ reason: 'question', item_hours: 30, times: 10 }, { reason: 'the secret plan', item_hours: 6, times: 4 }, { reason: 'toString', item_hours: 4, times: 1 }],
  trains: [{ repo: 'o/app', train: '20261207-1', pr: 'o/app#90', item_hours: 1 }, { repo: 'o/secret', train: '20261207-2', pr: 'o/secret#9', item_hours: 1 },
    { repo: 'o/app', train: 'secret', pr: '', item_hours: 1 }, { repo: 'o/app', train: '20261207-3', pr: 'o/secret#9', item_hours: 1 }] } });
const address = (view, r = report) => new URL(issueAddress(r, 'owner', view, 'https://github.com'));
const url = address(viewOf('?start=2026-12-07', now));
assert.equal(url.origin + url.pathname, 'https://github.com/o/app/issues/new');
assert.deepEqual([...url.searchParams.keys()], ['title', 'body']);
assert.equal(url.searchParams.get('title'), 'Slowdown: waiting for the owner, 40.0 item-hours (week of 2026-12-07)');
const body = url.searchParams.get('body');
assert.doesNotMatch(decodeURIComponent(url.href), /secret|toString/);
const lines = body.split('\n');
for (const line of ['- Worse: 40.0 h more than the week before', '- question: 30.0 h, 10 times', '- other: 10.0 h, 5 times', '- #1: 2.0 h, and still open', '- #10: 2.0 h',
  '- 3 more in this repo', '- 2 in other repos', '- 1 session', '- 20261207-1 (#90): 1.0 h', '- 20261207-3: 1.0 h',
  'To queue this issue, with its own number for N: `hopper add o/app#N`, then `hopper queue add o/app#N`.',
  'Made from hopper report slow, cause owner, week of 2026-12-07.']) assert(lines.includes(line), `${line} is not in\n${body}`);
assert(!lines.includes('- #11: 2.0 h'));
const going = { ...report, periods: [short('2026-12-20', { partial: true })] };
assert.match(address(viewOf('?by=day', now), going).searchParams.get('body'), /wasn't over.*\nMade from hopper report slow, cause owner, day 2026-12-20\.\n$/s);

// The page was opened before the week ended, and the report was read after that.
assert.doesNotMatch(address(viewOf('', now)).searchParams.get('body'), /wasn't over|same part/);

// A long one gets shorter, and keeps its marker.
const long = { ...aReport({ owner: { item_hours: 40, items: Array.from({ length: 10 }, (_, i) => waitedFor(`o/app#${i}${'1'.repeat(900)}`, 1)) } }) };
const cut = address(viewOf('', now), long);
assert(cut.href.length <= 7000 && cut.href.length > 4000, String(cut.href.length));
assert.match(cut.searchParams.get('body'), /more in this repo[^]*\nMade from hopper report slow, cause owner, week of 2026-12-14\.\n$/);
JS
}

@test "reports page: the marker is the one that hopper report slow --issues knows" {
  words <<'JS'
const now = Date.parse('2027-02-01T00:00:00Z');
let seen = 0;
for (const line of require('node:fs').readFileSync(process.env.MARKERS, 'utf8').split('\n')) {
  if (line === '' || line.startsWith('#')) continue;
  const [cause, by, start, marker] = line.split('\t');
  if (cause === '-') continue;
  assert.equal(issueMarker(cause, viewOf(`?by=${by}&start=${start}`, now)), marker);
  seen += 1;
}
assert(seen >= 2);
JS
}

@test "reports page: every reason that docs/conductor.md names is known" {
  words <<'JS'
const docs = require('node:fs').readFileSync(process.env.DOCS, 'utf8');
const codes = docs.slice(docs.indexOf('#### Why: the reason of an event'), docs.indexOf('A `bumped` event also has'));
const cells = [...codes.matchAll(/^\| `(?:bumped|parked|abandoned|stopped)` \| (.*) \|$/gm)].map((m) => m[1]);
const lists = [...docs.matchAll(/^ {2}- (?:bumped|reverted|parked|abandoned|stopped): (.*)$/gm)].map((m) => m[1]);
assert(cells.length === 4 && lists.length === 5, `${cells.length} ${lists.length}`);
const names = [...cells, ...lists].flatMap((text) => [...text.matchAll(/`([^`]+)`/g)].map((m) => m[1])).filter((name) => !name.startsWith('--') && !name.includes('train bump'));
assert(names.length > 30, String(names.length));
for (const name of [...names, 'not recorded', 'session paused']) assert(REASONS.has(name), name);
JS
}

@test "reports page: a week with its causes, links and trend" {
  browser '?start=2026-12-07' <<'JS'
// It is this week, so the address without a start would do; the page says that the week isn't over.
assert.deepEqual(waitingFor(), ['/report.json?from=2026-12-07&to=2026-12-13']);
const evil = '<img src=x>#1';
await reply(waitingFor()[0], aReport({ train: { item_hours: 14, times: 1, items: [waitedFor('o/app#7', 12), waitedFor(evil, 2), waitedFor('o/app#8', 0, { open: true })],
  trains: [{ repo: 'o/app', train: '20261207-1', pr: 'o/app#90', item_hours: 1 }, { repo: 'o/app', train: 'T9', pr: 'x y', item_hours: 1 }] } }, { repo: null, periods: [short('2026-11-30'), short('2026-12-07', { partial: true })] }));
assert.match(ids.period.textContent, /^7 December to 13 December 2026 · all repos$/);
assert.match(ids.note.textContent, /^This week isn't over: /);
assert.match(ids.report.textContent, /Waiting for a train14\.0 hWorse: 4\.0 h more than the same part of the week before \(\+40%\)/);
const to = Object.fromEntries(anchors(ids.report).map((a) => [a.textContent, a.attrs.href]));
assert.equal(to['o/app#7'], 'https://github.com/o/app/issues/7');
assert.equal(to['20261207-1'], 'https://github.com/o/app/pull/90');
assert.equal(to['30 November'], '/reports?start=2026-11-30');
assert.equal(to['7 December'], '/reports');
assert(!(evil in to) && ids.report.textContent.includes(evil)); // text, and no link
assert.equal(ids.report.all((c) => c.tag === 'img').length, 0);
for (const bad of ['https://example.com/x', 'javascript:alert(1)', 'http://github.com/o/app', 'x y', null]) {
  const [html, drawn] = [link(h, bad, 'a'), link(s, bad, 'a')];
  assert.deepEqual([html.tag, html.attrs.href, html.textContent, drawn.tag, drawn.attrs.href], ['span', undefined, 'a', 'g', undefined], String(bad));
}
assert.equal(item('o_corp/app#3').attrs.href, 'https://github.com/o_corp/app/issues/3');
assert.match(ids.report.textContent, /Still open, so not in the hourso\/app#8/);
const steps = Object.fromEntries(anchors(ids.steps).map((a) => [a.textContent, a.attrs.href]));
assert.deepEqual(steps, { '← Previous': '/reports?start=2026-11-30', Week: '/reports', Day: '/reports?by=day', 'All repos': '/reports', 'o/app': '/reports?repo=o%2Fapp', 'o/web': '/reports?repo=o%2Fweb' });
assert.deepEqual(waitingFor(), []); // GitHub isn't asked before a cause is opened
JS
}

@test "reports page: an address that names a cause opens it" {
  browser '?start=2026-11-30' <<'JS'
globalThis.location.hash = '#cause-ci';
let scrolled = 0;
El.prototype.scrollIntoView = () => { scrolled += 1; };
const byId = document.getElementById;
document.getElementById = (id) => ids.report.all((c) => c.attrs.id === id)[0] || byId(id);
await reply(waitingFor()[0], aReport({ ci: { item_hours: 1 } }));
assert.deepEqual([$('cause-ci').open, $('cause-train').open, scrolled], [true, undefined, 1]);
JS
}

@test "reports page: opening a cause finds the issue made before, or offers a new one" {
  browser '?start=2026-11-30' <<'JS'
const repos = [['o/app', 9], ['o/web', 3], ['o/three', 2], ['o/four', 1]].map(([repo, item_hours]) => ({ repo, item_hours }));
await reply(waitingFor()[0], aReport({ train: { item_hours: 15, repos }, ci: { item_hours: 1, repos: repos.slice(0, 1) } }, { repo: null }));
const open = async (name) => {
  const el = ids.report.all((c) => c.attrs.id === `cause-${name}`)[0];
  el.open = true;
  el.say('toggle');
  await settle();
  return el;
};
const train = await open('train');
const ask = (repo) => `/report.json?from=2026-11-30&to=2026-12-06&repo=o%2F${repo}&issues=1`;
assert.deepEqual(waitingFor(), ['app', 'web', 'three'].map(ask));
const own = (open, error = null) => aReport({ train: { item_hours: 9 }, ci: { item_hours: 1 } }, { issues: { error, open } });
await reply(ask('app'), own([{ cause: 'train', number: 5, url: 'https://github.com/o/app/issues/5' }]));
await reply(ask('web'), { ...own([]), repo: 'o/web' });
await reply(ask('three'), { ...own([], 'gh: not logged in'), repo: 'o/three' });
const offers = anchors(train).map((a) => [a.textContent, a.attrs.href.split('?')[0], a.attrs.target]);
assert.deepEqual(offers, [['o/app#5', 'https://github.com/o/app/issues/5', '_blank'], ['Create issue in o/web', 'https://github.com/o/web/issues/new', '_blank'],
  ['Create issue in o/three', 'https://github.com/o/three/issues/new', '_blank']]);
assert.match(train.textContent, /Already an issue: o\/app#5/);
assert.match(train.textContent, /Couldn't check for an earlier issue: gh: not logged in/);
// The same repo's report serves its other causes, and a cause without hours has nothing to offer.
const ci = await open('ci');
assert.deepEqual(anchors(ci).map((a) => a.textContent), ['Create issue in o/app']);
await open('deploy');
assert.deepEqual(waitingFor(), []);
JS
}

@test "reports page: it waits longer than a report under way and its own can take (#302)" {
  local minutes
  minutes="$(sed -n 's/^[[:space:]]*eventsLimit = \([0-9][0-9]*\) \* time\.Minute$/\1/p' "$REPO_ROOT/map/internal/hopper/hopper.go")"
  [ -n "$minutes" ] || fail "hopper.go has no line 'eventsLimit = N * time.Minute' any more; read the limit another way here."
  {
    printf 'const server = 2 * %s * 60000;\n' "$minutes"
    cat <<'JS'
assert(asked[0].limit > server, `the report: ${asked[0].limit}`);
await reply(waitingFor()[0], aReport({ train: { item_hours: 1, repos: [{ repo: 'o/app', item_hours: 1 }] } }, { repo: null }));
const el = ids.report.all((c) => c.attrs.id === 'cause-train')[0];
el.open = true;
el.say('toggle');
await settle();
assert.match(asked[0].url, /&issues=1$/);
assert(asked[0].limit > server, `the issue check: ${asked[0].limit}`);
JS
  } | browser '?start=2026-11-30'
}

@test "reports page: nothing recorded, a failure with another try, and a newer hopper" {
  browser '?by=day&start=2026-12-06&repo=o/app' <<'JS'
const url = '/report.json?from=2026-12-06&to=2026-12-06&repo=o%2Fapp';
const refuse = async (error) => { asked.splice(0, 1)[0].done({ ok: false, status: 502, json: async () => ({ error }) }); await settle(); };
await refuse("hopper: can't read the events log.");
assert.match(ids.report.textContent, /Couldn't read the report: hopper: can't read the events log\.Try again/);
const again = async () => { ids.report.all((c) => c.tag === 'button')[0].say('click'); await settle(); };
await again();
await reply(url, aReport({}, { version: 2 }));
assert.match(ids.report.textContent, /hopper was updated/);
await again();
const none = { events: 0, item_hours: byCause(0), collisions: { bumps: 0, in_review: 0, rate: null } };
await reply(url, aReport({ train: { open: 2, items: [waitedFor('o/app#1', 0, { open: true })] } }, { events: 0, periods: [short('2026-12-05', { ...none, covered: false }), short('2026-12-06', none)] }));
const said = ids.report.textContent;
assert.match(said, /^Nothing recorded in this day\./);
assert.match(said, /6 Decembernothing recorded––5 Decemberbefore the log––/);
assert.doesNotMatch(said, /0\.0/);
assert.equal(ids.report.all((c) => c.tag === 'details').length, 0);
JS
  browser '?start=2027-01-04' <<'JS'
assert.equal(ids.period.textContent, "That week hasn't begun yet.");
assert.deepEqual(anchors(ids.report).map((a) => a.attrs.href), ['/reports']);
assert.deepEqual(waitingFor(), []);
JS
}
