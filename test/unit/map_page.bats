#!/usr/bin/env bats
# The map page's geometry and words (map/internal/page/layout.js) and when it reads what
# (live.js), run in Node. Without Node
# these are skipped, except in CI, where a missing Node is a failure.

load '../helpers'

setup() {
  use_temp_home
  command -v node >/dev/null 2>&1 && return 0
  [ -z "${CI:-}" ] || fail "Node is not installed, and CI must run the map page's tests."
  skip "Node is not installed; install it to test the map page."
}

# Run the test's JavaScript, from stdin, after layout.js and live.js and in the same scope.
page() {
  cat "$REPO_ROOT/map/internal/page/layout.js" "$REPO_ROOT/map/internal/page/live.js" - >"$BATS_TEST_TMPDIR/page.js"
  TZ=UTC run node "$BATS_TEST_TMPDIR/page.js"
  [ "$status" -eq 0 ] || fail "$output"
}

@test "map page: lines never cross and stay on the map, for 1 to 12 repos" {
  page <<'JS'
const assert = require('node:assert');
const segments = (l) => l.points.slice(1).map((p, i) => [l.points[i], p]);
const side = (a, b, c) => Math.sign((b[0] - a[0]) * (c[1] - a[1]) - (b[1] - a[1]) * (c[0] - a[0]));
const apart = (a, b, c, d) => Math.max(a, b) < Math.min(c, d) || Math.max(c, d) < Math.min(a, b);
const cross = ([a, b], [c, d]) => !apart(a[0], b[0], c[0], d[0]) && !apart(a[1], b[1], c[1], d[1]) && side(a, b, c) * side(a, b, d) <= 0 && side(c, d, a) * side(c, d, b) <= 0;
assert(cross([[0, 0], [2, 2]], [[0, 2], [2, 0]]));
assert(!cross([[0, 0], [2, 0]], [[0, 1], [2, 1]]) && !cross([[0, 0], [2, 0]], [[3, 0], [5, 0]]));
for (let n = 1; n <= 12; n++) {
  const map = layout(n);
  assert.equal(map.lines.length, n);
  map.lines.forEach((line, i) => {
    for (const [x, y] of line.points) assert(x >= 0 && x <= map.width && y >= 90 && y <= map.height - 90, `${n}: ${x} ${y}`);
    const [x, y] = line.points[0];
    assert(x > map.desk.x && x < map.desk.x + map.desk.w && (y === map.desk.y || y === map.desk.y + map.desk.h));
    for (const other of map.lines.slice(i + 1)) {
      for (const a of segments(line)) for (const b of segments(other)) assert(!cross(a, b), `${n}: line ${i} is crossed`);
    }
  });
}
assert.equal(layout(0).lines.length, 0);
JS
}

@test "map page: each station is on its line, in order, and in its zone" {
  page <<'JS'
const assert = require('node:assert');
const map = layout(8);
const inside = (zone, x) => x > zone.x && x < zone.x + zone.w;
const [github, mac] = map.zones;
for (const line of map.lines) {
  let before = 0;
  for (const s of line.stations) {
    const p = pointAt(line, s.distance);
    assert(Math.abs(p.x - s.x) < 0.01 && Math.abs(p.y - line.y) < 0.01, s.name);
    assert.equal(Math.abs(p.angle), line.right > 0 ? 0 : 180);
    assert(s.distance > before);
    before = s.distance;
  }
  const where = line.stations.map((s) => (inside(mac, s.x) ? 'mac' : inside(github, s.x) ? 'github' : 'production'));
  assert.deepEqual(where, ['mac', 'mac', 'mac', 'github', 'github', 'production', 'production', 'production']);
  const end = line.points.at(-1);
  assert.deepEqual([pointAt(line, 1e6).x, pointAt(line, 1e6).y], end);
  assert.deepEqual([pointAt(line, -5).x, pointAt(line, -5).y], line.points[0]);
}
JS
}

@test "map page: every phase has its station, and an unknown one shows its own name" {
  page <<'JS'
const assert = require('node:assert');
const at = (p) => stationOf(p).station;
assert.deepEqual(['assembled', 'gate', 'review', 'ci', 'merge', 'deploy', 'verify', 'revert', 'finish'].map(at),
  ['Platform', 'Platform', 'Review', 'CI', 'Merge', 'Deploy', 'Verify', 'Verify', 'Terminus']);
assert.deepEqual(stationOf('ci'), { station: 'CI', words: 'CI' });
assert.deepEqual(stationOf('revert'), { station: 'Verify', words: 'revert' });
assert.deepEqual(stationOf('checks'), { station: 'Verify', words: 'checks' });
assert.deepEqual(stationOf('paint'), { station: 'Platform', words: 'paint' });
assert.deepEqual(stationOf('toString'), { station: 'Platform', words: 'toString' });
JS
}

@test "map page: the Todo counts in plain words" {
  page <<'JS'
const assert = require('node:assert');
const words = (takeable, a, b, c, d) => todoWords({ takeable, held: { 'needs-owner': a, 'owner-task': b, 'store-release': c, wontfix: d } });
assert.equal(words(0, 23, 9, 1, 0), '0 ready for a lane; 23 need your answer; 9 are your tasks; 1 waits for the store release');
assert.equal(words(4, 1, 1, 2, 3), "4 ready for a lane; 1 needs your answer; 1 is your task; 2 wait for the store release; 3 won't be done");
assert.equal(words(2, 0, 0, 0, 0), '2 ready for a lane');
JS
}

@test "map page: a held item says what it waits for, with the repo only when it's another one" {
  page <<'JS'
const assert = require('node:assert');
const words = (...refs) => waitingWords({ for: refs }, 'Orchard/Web');
assert.equal(words('orchard/web#67'), 'Waiting for #67');
assert.equal(words('orchard/web#67', 'orchard/api#3'), 'Waiting for #67, orchard/api#3');
JS
}

@test "map page: only a shipped train is called shipped" {
  page <<'JS'
const assert = require('node:assert');
const now = Date.parse('2026-12-12T15:00:00Z');
const words = (status, when = '2026-12-12T09:05:00Z') => lastTrainWords({ status, when }, now);
assert.deepEqual(words('shipped'), { text: 'last shipped 09:05', tone: 'go' });
assert.deepEqual(words('reverted'), { text: 'reverted 09:05', tone: 'stop' });
assert.deepEqual(words('abandoned'), { text: 'abandoned 09:05', tone: 'wait' });
assert.deepEqual(words('revert-failed'), { text: 'revert failed 09:05', tone: 'stop' });
assert.equal(words('shipped', '2026-12-11T22:10:00Z').text, 'last shipped Dec 11 22:10');
assert.equal(words('shipped', null).text, 'last shipped');
assert.equal(words('parked').text, 'parked 09:05');
// Nothing was deployed (#86).
assert.equal(lastTrainWords({ status: 'shipped', when: null, merge_only: true }, now).text, 'last merged');
assert.equal(lastTrainWords({ status: 'reverted', when: null, merge_only: true }, now).text, 'reverted');
JS
}

@test "map page: the events list leaves out the frequent kinds, by kind and not by notify" {
  page <<'JS'
const assert = require('node:assert');
const quiet = ['stop', 'ready', 'claimed', 'queued', 'started', 'in-review'];
const loud = ['assembled', 'merging', 'shipped', 'bumped', 'reverted', 'revert-failed', 'push-refused', 'stopped', 'post-deploy-failed', 'parked', 'abandoned', 'paused', 'resumed'];
assert.deepEqual(shownEvents(quiet.map((kind) => ({ kind }))), []);
assert.deepEqual(shownEvents(loud.map((kind) => ({ kind, notify: false }))).map((e) => e.kind), loud);
assert(sameRepo('Orchard/Web', 'orchard/web') && !sameRepo('orchard/web', 'orchard/api'));
JS
}

@test "map page: the light turns amber after 200 seconds, without the live stream, and for every kind of failure" {
  page <<'JS'
const assert = require('node:assert');
const t = Date.parse('2026-12-12T15:00:00Z');
const why = (state, ms) => freshness({ last: null, opened: t, problem: '', stream: { live: true, down: false }, ...state }, t + ms).why;
const snap = (more) => ({ last: { at: t, snap: { age_seconds: 4, stale: false, error: null, ...more } } });
assert.equal(why({}, 199000), '');
assert.match(why({}, 201000), /more than 200 seconds/);
assert.equal(why({ problem: 'no hopper' }, 0), 'no hopper');
assert.equal(why(snap(), 196000), '');
assert.match(why(snap(), 197000), /more than 200 seconds/);
const lost = { stream: { live: false, down: true } };
assert.match(why(lost, 0), /live stream is down/);
assert.match(why({ ...snap(), ...lost }, 0), /live stream is down/);
assert.equal(why({ ...snap(), ...lost, problem: 'no answer' }, 0), 'no answer');
assert.equal(why({ ...snap(), stream: { live: false, down: false } }, 0), '');
assert.equal(why({ ...snap(), problem: 'no answer' }, 0), 'no answer');
assert.equal(why(snap({ stale: true, error: 'it broke' }), 0), 'it broke');
assert.notEqual(why(snap({ stale: true }), 0), '');
const board = { read_at: '2026-12-12T14:59:20Z', error: null };
assert.equal(why(snap({ board }), 0), '');
assert.equal(why(snap({ board: { ...board, error: 'rate limit' } }), 0), 'rate limit');
const text = (live) => freshness({ ...snap({ board }), opened: t, problem: '', stream: { live, down: !live } }, t).text;
assert.equal(text(true), 'Live. Updated 4 s ago, board read 40 s ago');
assert.equal(text(false), 'Updated 4 s ago, board read 40 s ago');
JS
}

@test "map page: a long event text is cut to its first line and 200 characters" {
  page <<'JS'
const assert = require('node:assert');
assert.equal(brief('#5 bumped: tests failed\nline 1\nline 2'), '#5 bumped: tests failed');
assert.equal(brief('x'.repeat(200)), 'x'.repeat(200));
assert.equal(brief('x'.repeat(201)), `${'x'.repeat(199)}…`);
assert.equal(brief(null), '');
JS
}

@test "map page: cars that left with a train are not at the platform" {
  page <<'JS'
const assert = require('node:assert');
const platform = { checked_at: '2026-12-12T10:00:00Z', ready: [{ pr: 1 }, { pr: 2 }, { pr: 3 }] };
const past = (status, when = '2026-12-12T11:00:00Z') => ({ id: 'a', status, when });
const left = (repo, seen = [['a', [1, 2]]]) => waitingCars({ platform, train: null, last_train: null, ...repo }, new Map(seen)).map((c) => c.pr);
assert.deepEqual(left({}), [1, 2, 3]);
assert.deepEqual(left({ train: { id: 'b', cars: [3] } }), [1, 2]);
assert.deepEqual(left({ last_train: past('shipped') }), [3]);
assert.deepEqual(left({ last_train: past('shipped', '2026-12-12T09:00:00Z') }), [1, 2, 3]);
assert.deepEqual(left({ last_train: past('reverted') }), [1, 2, 3]);
assert.deepEqual(left({ last_train: past('shipped') }, []), [1, 2, 3]);
JS
}

@test "map page: the tone classes colour every SVG element, a tspan too" {
  local tone
  for tone in go wait stop; do
    run grep -E "^svg \\.$tone \{ fill: var\(--$tone\)" "$REPO_ROOT/map/internal/page/map.css"
    [ "$status" -eq 0 ] || fail "map.css has no svg .$tone rule with a fill."
  done
}

# The events as train assemble and depart write them; test/integration/train_depart.bats has the
# same texts.
EVENTS="
const assembled = { kind: 'assembled', repo: 'o/app', ref: 'o/app#900', text: 'train 20261212-1: o/app#301, o/app#302', train: '20261212-1' };
const stop = (phase) => ({ kind: 'stop', repo: 'o/app', ref: 'o/app#900', text: \`train 20261212-1 at \${phase}\`, train: '20261212-1' });
const merging = { kind: 'merging', repo: 'o/app', ref: 'o/app#900', text: \"train 20261212-1 is merging and deploying; don't merge by hand until it ships\", train: '20261212-1' };
const shipped = { kind: 'shipped', repo: 'o/app', ref: 'o/app#900', text: 'train 20261212-1 shipped abc1234: o/app#301, o/app#302', train: '20261212-1' };
const abandoned = { kind: 'abandoned', repo: 'o/app', ref: 'o/app#900', text: 'train 20261212-1 abandoned: stopped at CI', train: '20261212-1' };
"

@test "map page: a train's events move it before the next snapshot (#43)" {
  {
    printf '%s' "$EVENTS"
    cat <<'JS'
const assert = require('node:assert');
const none = [{ repo: 'o/two', train: null, last_train: null }, { repo: 'O/App', train: null, last_train: { id: '20261211-9' }, hopper: { queued: 2 } }];
let repos = applyEvent(none, assembled);
assert.deepEqual(repos[1], { ...none[1], train: { id: '20261212-1', phase: 'assembled', cars: [301, 302], release_pr: 900 } });
assert.equal(repos[0], none[0]);
assert.equal(none[1].train, null);
assert.equal(applyEvent(repos, assembled), repos);
const phase = (event) => {
  repos = applyEvent(repos, event);
  return repos[1].train.phase;
};
assert.equal(phase(stop('ci')), 'ci');
assert.equal(applyEvent(repos, stop('ci')), repos);
assert.equal(phase(merging), 'merge');
assert.equal(phase(stop('paint')), 'paint');
assert.equal(phase(shipped), 'finish');
assert.deepEqual(repos[1].train.cars, [301, 302]);
assert.equal(applyEvent(repos, abandoned)[1].train, null);

// What doesn't fit changes nothing.
const same = (list, event) => assert.equal(applyEvent(list, event), list, JSON.stringify(event));
same(none, stop('ci'));
same(none, shipped);
same(none, { ...assembled, text: 'train 20261212-1: ' });
same(none, { ...assembled, ref: null });
same(none, { ...assembled, train: null });
same([{ ...none[1], last_train: { id: '20261212-1' } }], assembled);
for (const other of [{ ...stop('verify'), train: '20261212-2' }, { ...stop('verify'), repo: 'o/else' }, { ...stop('verify'), repo: null },
  { ...stop('verify'), text: null }, { kind: 'bumped', repo: 'o/app', text: 'x', train: '20261212-1' }, { kind: 'toString', repo: 'o/app', train: '20261212-1' }, {}]) same(repos, other);
JS
  } | page
}

@test "map page: only recent events move anything, and a snapshot always has the last word (#43)" {
  {
    printf '%s' "$EVENTS"
    cat <<'JS'
const assert = require('node:assert');
const now = Date.parse('2026-12-12T15:00:00Z');
const at = (event, ago) => ({ ...event, time: new Date(now - ago * 1000).toISOString() });
assert(isRecent(at({}, 90), now) && !isRecent(at({}, 91), now) && !isRecent({}, now) && !isRecent({ time: 'x' }, now));

const snap = (phase) => [{ repo: 'o/app', last_train: null, train: phase && { id: '20261212-1', phase, cars: [301], release_pr: 900 } }];
const shown = pageRepos();
shown.asked();
let repos = shown.got(snap('ci'), 'today');
assert.deepEqual(repos, snap('ci'));
shown.asked();
assert.equal(shown.got(snap('ci'), 'today'), null);
assert.notEqual(shown.got(snap('ci'), 'tomorrow'), null);
assert.equal(shown.moved(repos, [at(stop('merge'), 91)], now), repos);
assert.equal(shown.got(snap('ci'), 'tomorrow'), null);

// GitHub refused the merge and hopper went back to ci without an event: the same snapshot as
// before moves the train back.
repos = shown.moved(repos, [at(stop('merge'), 1)], now);
assert.equal(repos[0].train.phase, 'merge');
shown.asked();
assert.deepEqual(shown.got(snap('ci'), 'tomorrow'), snap('ci'));

// An event that comes while a snapshot is under way isn't undone by it.
shown.asked();
repos = shown.moved(snap('ci'), [at(stop('merge'), 1)], now);
assert.equal(shown.got(snap('ci'), 'tomorrow')[0].train.phase, 'merge');
shown.asked();
assert.deepEqual(shown.got(snap('ci'), 'tomorrow'), snap('ci'));
JS
  } | page
}

# A clock, timers, a server and EventSource for live.js. `pass` lets seconds go by, with a tick
# each, as map.js does.
WORLD="
const assert = require('node:assert');
let time = 1000000;
let timers = [];
const streams = [];
const polls = [];
const given = [];
let back = 0;
let answer = () => ({ end: 5, events: [{ n: 5 }], reset: false });
const now = () => time;
const later = (act, ms) => timers.push({ act, at: time + ms });
const settle = async () => { for (let i = 0; i < 10; i++) await null; };
const go = async (ms) => {
  time += ms;
  const due = timers.filter((t) => t.at <= time);
  timers = timers.filter((t) => t.at > time);
  due.forEach((t) => t.act());
  await settle();
};
const connect = (url) => {
  const heard = {};
  const stream = { url, closed: false, close() { this.closed = true; }, addEventListener: (name, act) => { heard[name] = act; },
    say: (name, id, data) => heard[name]({ lastEventId: String(id), data: JSON.stringify(data) }) };
  streams.push(stream);
  return stream;
};
const getJSON = async (url) => { polls.push(url); return answer(url); };
const onEvents = (events, how) => given.push([events.map((e) => e.n), how.first, how.reset]);
const pass = async (reader, seconds) => { for (let i = 0; i < seconds; i++) { await go(1000); reader.tick(); await settle(); } };
const follow = async () => {
  const log = followLog({ connect, getJSON, now, later, onEvents, onBack: () => { back += 1; } });
  log.show();
  await settle();
  return log;
};
(async () => {
"
world() { # the test's JavaScript on stdin
  {
    printf '%s' "$WORLD"
    cat
    printf '})().catch((err) => { console.error(err); process.exit(1); });\n'
  } | page
}

@test "map page: the stream takes over after the first events, and then nothing polls (#43)" {
  world <<'JS'
const log = await follow();
assert.deepEqual(polls, ['/events.json']);
assert.deepEqual(given, [[[5], true, false]]);
assert.equal(streams.length, 1);
assert.equal(streams[0].url, '/events?since=5');
assert.deepEqual(log.state(), { live: false, down: false, problem: '' });
streams[0].say('open');
assert.equal(log.state().live, true);
// A burst comes as one batch; a line we have is dropped.
streams[0].say('event', 5, { n: 5 });
streams[0].say('event', 6, { n: 6 });
streams[0].say('event', 8, { n: 8 });
streams[0].say('event', 8, { n: 8 });
await go(50);
assert.deepEqual(given.slice(1), [[[6, 8], false, false]]);
for (let i = 0; i < 20; i++) {
  await pass(log, 15);
  streams[0].say('heartbeat', '', {});
}
assert.equal(streams.length, 1);
assert.equal(polls.length, 1);
assert.equal(log.state().live, true);
assert.equal(back, 0);
JS
}

@test "map page: with the stream blocked, events come by polling once a minute (#43)" {
  world <<'JS'
const log = await follow();
answer = (url) => ({ end: 7, events: url.endsWith('=5') ? [{ n: 6 }, { n: 7 }] : [], reset: false });
const block = async (seconds) => {
  for (let i = 0; i < seconds; i++) {
    await pass(log, 1);
    if (!streams.at(-1).closed) streams.at(-1).say('error');
  }
};
await block(59);
assert.deepEqual(log.state(), { live: false, down: true, problem: '' });
assert.deepEqual(polls, ['/events.json']);
await block(1);
assert.deepEqual(polls, ['/events.json', '/events.json?since=5']);
assert.deepEqual(given[1], [[6, 7], false, false]);
await block(120);
assert.deepEqual(polls.slice(2), ['/events.json?since=7', '/events.json?since=7']);
assert.equal(given.length, 2);
// Opened again after 5, 10, 20, 40 and then every 60 seconds, from the line we have.
assert.equal(streams.length, 6);
assert.equal(streams.at(-1).url, '/events?since=7');
// It works again: the map is told, and the next loss starts from 5 seconds.
for (let i = 0; i < 60 && streams.at(-1).closed; i++) await pass(log, 1);
const stream = streams.at(-1);
assert.equal(stream.closed, false);
stream.say('open');
assert.equal(back, 1);
assert.deepEqual(log.state(), { live: true, down: false, problem: '' });
stream.say('error');
const before = streams.length;
await pass(log, 4);
assert.equal(streams.length, before);
await pass(log, 1);
assert.equal(streams.length, before + 1);
JS
}

@test "map page: a silent stream is down after 35 seconds, and an old one is not heard (#43)" {
  world <<'JS'
const log = await follow();
streams[0].say('open');
await pass(log, 35);
assert.equal(log.state().live, true);
await pass(log, 1);
assert.deepEqual(log.state(), { live: false, down: true, problem: '' });
assert(streams[0].closed);
streams[0].say('event', 6, { n: 6 });
streams[0].say('heartbeat', '', {});
await go(50);
assert.equal(given.length, 1);
assert.equal(log.state().live, false);
JS
}

@test "map page: a log that starts again clears the feed, from the stream or a poll (#43)" {
  world <<'JS'
const log = await follow();
streams[0].say('open');
streams[0].say('event', 6, { n: 6 });
streams[0].say('reset', 0, {});
streams[0].say('event', 1, { n: 1 });
await go(50);
assert.deepEqual(given[1], [[1], false, true]);
streams[0].say('error');
answer = () => ({ end: 0, events: [], reset: true });
await pass(log, 60);
assert.equal(polls.at(-1), '/events.json?since=1');
assert.deepEqual(given[2], [[], false, true]);
assert.equal(streams.at(-1).url, '/events?since=0');
assert.equal(streams.at(-1).closed, false);
JS
}

@test "map page: a poll that the stream overtook is dropped (#43)" {
  world <<'JS'
const log = await follow();
let reply;
answer = () => new Promise((done) => { reply = done; });
while (polls.length < 2) {
  if (!streams.at(-1).closed) streams.at(-1).say('error');
  await pass(log, 1);
}
while (streams.at(-1).closed) await pass(log, 1); // the next try, with the poll still under way
const stream = streams.at(-1);
stream.say('open');
stream.say('event', 6, { n: 6 });
await go(50);
reply({ end: 6, events: [{ n: 6 }], reset: false });
await settle();
assert.deepEqual(given.slice(1), [[[6], false, false]]);
JS
}

@test "map page: a poll that fails after the stream came back says nothing (#43)" {
  world <<'JS'
const log = await follow();
let refuse;
answer = () => new Promise((done, fail) => { refuse = fail; });
while (polls.length < 2) {
  if (!streams.at(-1).closed) streams.at(-1).say('error');
  await pass(log, 1);
}
while (streams.at(-1).closed) await pass(log, 1); // the next try, with the poll still under way
streams.at(-1).say('open');
refuse(new Error('too late'));
await settle();
assert.deepEqual(log.state(), { live: true, down: false, problem: '' });
JS
}

@test "map page: the first events are asked for again after 5 seconds, and the reason shows (#43)" {
  world <<'JS'
answer = () => { throw new Error('no hopper'); };
const log = await follow();
assert.equal(log.state().problem, 'no hopper');
await pass(log, 4);
assert.equal(polls.length, 1);
answer = () => ({ end: 0, events: [], reset: false });
await pass(log, 1);
assert.deepEqual(polls, ['/events.json', '/events.json']);
assert.equal(log.state().problem, '');
assert.equal(streams[0].url, '/events?since=0');
JS
}

@test "map page: a hidden page has no stream and reads nothing, and goes on where it was (#43)" {
  world <<'JS'
const log = await follow();
let reads = 0;
const snapshots = refresher({ read: async () => { reads += 1; }, now, later });
snapshots.show();
await settle();
streams[0].say('open');
streams[0].say('event', 9, { n: 9 });
log.hide();
snapshots.hide();
assert(streams[0].closed);
await pass(log, 300);
await pass(snapshots, 300);
assert.equal(reads, 1);
assert.equal(polls.length, 1);
assert.equal(streams.length, 1);
assert.equal(log.state().down, false);
log.show();
snapshots.show();
await settle();
assert.equal(streams[1].url, '/events?since=9');
assert.equal(reads, 2);
JS
}

@test "map page: the snapshot is read once a minute, and once after a burst of events (#43)" {
  world <<'JS'
const reads = [];
let finish;
const snapshots = refresher({ read: () => new Promise((done, fail) => { reads.push(time); finish = { done, fail }; }), now, later });
snapshots.show();
finish.done();
await settle();
await pass(snapshots, 59);
assert.equal(reads.length, 1);
await pass(snapshots, 1);
assert.equal(reads.length, 2);
finish.done();
await settle();
for (let i = 0; i < 5; i++) snapshots.soon();
assert.equal(reads.length, 2);
await go(1000);
assert.equal(reads.length, 3);
// Events during a read: one more read after it, never two at a time.
snapshots.soon();
await go(1000);
snapshots.soon();
await pass(snapshots, 70);
assert.equal(reads.length, 3);
finish.fail(new Error('no answer'));
await settle();
assert.equal(snapshots.state().problem, 'no answer');
await go(1000);
assert.equal(reads.length, 4);
finish.done();
await settle();
assert.equal(snapshots.state().problem, '');
await pass(snapshots, 59);
assert.equal(reads.length, 4);
JS
}

# Just enough of a browser to run map.js itself after live.js: elements that keep their children, a
# clock that `pass` moves, and a server whose answers the test gives by hand with `reply`.
BROWSER="
const assert = require('node:assert');
const start = Date.parse('2026-12-12T15:00:00Z');
let time = start;
Date.now = () => time;
class El {
  constructor() { Object.assign(this, { children: [], attrs: {}, textContent: '', classList: { toggle() {} }, origin: 'https://github.com/holtonma/hopper' }); }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  getAttribute(name) { return this.attrs[name] ?? null; }
  append(...more) { this.children.push(...more); }
  replaceChildren(...all) { this.children = all; }
  contains() { return false; }
  addEventListener() {}
  remove() {}
}
const ids = {};
const root = new El();
globalThis.document = { hidden: false, activeElement: null, addEventListener() {}, getElementById: (id) => (ids[id] ??= new El()),
  querySelector: () => root, createElement: () => new El(), createElementNS: () => new El() };
globalThis.matchMedia = () => ({ matches: true });
globalThis.requestAnimationFrame = () => 0;
globalThis.cancelAnimationFrame = () => {};
globalThis.EventSource = class { constructor(url) { streams.push(url); } addEventListener() {} close() {} };
const streams = [];
const asked = [];
globalThis.fetch = (url) => new Promise((done) => { asked.push({ url, done }); });
let timers = [];
let everySecond;
globalThis.setTimeout = (act, ms) => timers.push({ act, at: time + ms });
globalThis.setInterval = (act) => { everySecond = act; };
const settle = async () => { for (let i = 0; i < 20; i++) await null; };
const pass = async (seconds) => {
  for (let i = 0; i < seconds; i++) {
    time += 1000;
    const due = timers.filter((t) => t.at <= time);
    timers = timers.filter((t) => t.at > time);
    due.forEach((t) => t.act());
    everySecond();
    await settle();
  }
};
const waitingFor = () => asked.map((a) => a.url);
const reply = async (url, body) => {
  const at = asked.findIndex((a) => a.url === url);
  assert(at >= 0, 'the page did not ask for ' + url);
  asked.splice(at, 1)[0].done({ ok: true, json: async () => body });
  await settle();
};
const snap = (phase) => ({ age_seconds: 0, stale: false, error: null, repos: [{ repo: 'o/app', enabled: true, signal: 'go', window: null, budget: null, lanes: [],
  hopper: { queued: 0, in_progress: 0, in_review: 0, needs_you: 0, next: [], todo: { takeable: 0, held: {} } }, platform: { checked_at: null, ready: [], parked: [] },
  train: { id: '20261212-1', phase, cars: [301], release_pr: 900 }, last_train: null, destination: null }] });
const written = (seconds, event) => ({ ...event, time: new Date(time - seconds * 1000).toISOString() });
"
browser() { # the test's JavaScript on stdin
  {
    printf '%s' "$BROWSER" "$EVENTS"
    cat "$REPO_ROOT/map/internal/page/map.js"
    printf '(async () => {\nconst phase = () => repos[0].train.phase;\n'
    cat
    printf '})().catch((err) => { console.error(err); process.exit(1); });\n'
  } | page
}

@test "map page: an event between the first snapshot and the first events moves the train (#43)" {
  browser <<'JS'
assert.deepEqual(waitingFor(), ['/snapshot.json', '/events.json']);
await reply('/snapshot.json', snap('ci'));
assert.equal(phase(), 'ci');
// The stream starts after line 5, so it never sends this one.
await reply('/events.json', { end: 5, events: [written(0, stop('merge'))], reset: false });
assert.deepEqual(streams, ['/events?since=5']);
assert.equal(phase(), 'merge');
// The snapshot is read again a second later, not at the next minute, and has the last word.
assert.deepEqual(waitingFor(), []);
await pass(1);
assert.deepEqual(waitingFor(), ['/snapshot.json']);
await reply('/snapshot.json', snap('deploy'));
assert.equal(phase(), 'deploy');
await pass(50);
assert.deepEqual(waitingFor(), []);
JS
}

@test "map page: first events that come before the first snapshot are not undone by it (#43)" {
  browser <<'JS'
await reply('/events.json', { end: 5, events: [written(0, stop('merge'))], reset: false });
assert.deepEqual(repos, []);
await reply('/snapshot.json', snap('ci'));
assert.equal(phase(), 'merge');
await pass(1);
await reply('/snapshot.json', snap('ci'));
assert.equal(phase(), 'ci');
JS
}

@test "map page: old first events move nothing and cost no second snapshot (#43)" {
  browser <<'JS'
await reply('/snapshot.json', snap('ci'));
await reply('/events.json', { end: 5, events: [written(91, stop('merge'))], reset: false });
assert.equal(phase(), 'ci');
await pass(50);
assert.deepEqual(waitingFor(), []);
JS
}
