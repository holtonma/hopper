#!/usr/bin/env bats
# The map page's geometry and words (map/internal/page/layout.js), run in Node. Without Node
# these are skipped, except in CI, where a missing Node is a failure.

load '../helpers'

setup() {
  use_temp_home
  command -v node >/dev/null 2>&1 && return 0
  [ -z "${CI:-}" ] || fail "Node is not installed, and CI must run the map page's tests."
  skip "Node is not installed; install it to test the map page."
}

# Run the test's JavaScript, from stdin, after layout.js and in the same scope.
page() {
  cat "$REPO_ROOT/map/internal/page/layout.js" - >"$BATS_TEST_TMPDIR/page.js"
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
assert.deepEqual(stationOf('paint'), { station: 'Platform', words: 'paint' });
assert.deepEqual(stationOf('toString'), { station: 'Platform', words: 'toString' });
JS
}

@test "map page: the Todo counts in plain words" {
  page <<'JS'
const assert = require('node:assert');
const words = (takeable, a, b, c, d) => todoWords({ takeable, held: { 'needs-owner': a, 'owner-task': b, 'store-release': c, wontfix: d } });
assert.deepEqual(words(0, 23, 9, 1, 0), ['0 ready for a lane', '23 waiting for your answer', '9 your own tasks', '1 waiting for the store release']);
assert.deepEqual(words(4, 1, 1, 2, 3), ['4 ready for a lane', '1 waiting for your answer', '1 your own task', '2 waiting for the store release', "3 won't be done"]);
assert.deepEqual(words(2, 0, 0, 0, 0), ['2 ready for a lane']);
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
JS
}

@test "map page: the events list leaves out the frequent kinds, by kind and not by notify" {
  page <<'JS'
const assert = require('node:assert');
const quiet = ['stop', 'ready', 'claimed', 'queued', 'started', 'in-review'];
const loud = ['assembled', 'merging', 'shipped', 'bumped', 'reverted', 'revert-failed', 'stopped', 'post-deploy-failed', 'parked', 'abandoned', 'paused', 'resumed'];
assert.deepEqual(shownEvents(quiet.map((kind) => ({ kind }))), []);
assert.deepEqual(shownEvents(loud.map((kind) => ({ kind, notify: false }))).map((e) => e.kind), loud);
assert(sameRepo('Orchard/Web', 'orchard/web') && !sameRepo('orchard/web', 'orchard/api'));
JS
}

@test "map page: the light turns amber after 30 seconds, and for every kind of failure" {
  page <<'JS'
const assert = require('node:assert');
const t = Date.parse('2026-12-12T15:00:00Z');
const why = (state, ms) => freshness({ last: null, opened: t, problem: '', ...state }, t + ms).why;
const snap = (more) => ({ last: { at: t, snap: { age_seconds: 4, stale: false, error: null, ...more } } });
assert.equal(why({}, 29000), '');
assert.match(why({}, 31000), /more than 30 seconds/);
assert.equal(why({ problem: 'no hopper' }, 0), 'no hopper');
assert.equal(why(snap(), 25000), '');
assert.equal(why(snap(), 26000), '');
assert.match(why(snap(), 27000), /more than 30 seconds/);
assert.equal(why({ ...snap(), problem: 'no answer' }, 0), 'no answer');
assert.equal(why(snap({ stale: true, error: 'it broke' }), 0), 'it broke');
assert.notEqual(why(snap({ stale: true }), 0), '');
const board = { read_at: '2026-12-12T14:59:20Z', error: null };
assert.equal(why(snap({ board }), 0), '');
assert.equal(why(snap({ board: { ...board, error: 'rate limit' } }), 0), 'rate limit');
assert.equal(freshness({ ...snap({ board }), opened: t, problem: '' }, t).text, 'Updated 4 s ago, board read 40 s ago');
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

@test "map page: how active a repo is, for each group" {
  page <<'JS'
const assert = require('node:assert');
const of = ({ hopper, todo, parked = [], ready = 0, ...more } = {}) => activityOf({
  repo: 'o/a', signal: 'go', train: null, last_train: null, platform: { ready: [], parked },
  hopper: { queued: 0, in_progress: 0, in_review: 0, needs_you: 0, todo: { takeable: 0, held: { 'needs-owner': 0, 'owner-task': 0, 'store-release': 0, wontfix: 0, ...todo } }, ...hopper }, ...more,
}, ready);
const group = (repo) => of(repo).group;
for (const phase of ['assembled', 'deploy']) assert.equal(group({ train: { id: 't', phase, cars: [] } }), 1);
assert.equal(group({ hopper: { in_progress: 1 } }), 2);
assert.equal(group({ hopper: { in_review: 1 } }), 2);
assert.equal(group({ ready: 1 }), 2);
assert.equal(group({ hopper: { in_review: 1 }, parked: [{ pr: 1, reasons: ['draft'] }] }), 2);
assert.equal(of({ hopper: { in_progress: 2, in_review: 3 }, ready: 2 }).moving, 5);
assert.equal(of({ hopper: { in_review: 1 }, ready: 2 }).moving, 2);
for (const repo of [{ hopper: { queued: 1 } }, { hopper: { needs_you: 1 } }, { todo: { 'needs-owner': 1 } }, { todo: { 'owner-task': 1 } },
  { parked: [{ pr: 1, reasons: ['draft'] }] }, { last_train: { id: 't', status: 'revert-failed' } }]) assert.equal(group(repo), 3, JSON.stringify(repo));
assert.equal(group(), 4);
assert.equal(group({ todo: { 'store-release': 2, wontfix: 1 } }), 4);
assert.equal(group({ hopper: { todo: { takeable: 9 } } }), 4);
assert.equal(group({ last_train: { id: 't', status: 'shipped' } }), 4);
assert.equal(group({ signal: 'stop' }), 4);
assert.equal(group({ signal: 'stop', hopper: { queued: 1 } }), 3);
JS
}

@test "map page: the busiest repo is first, ties go by the newest event, then by name" {
  page <<'JS'
const assert = require('node:assert');
const a = (repo, group, moving = 0) => ({ repo, group, moving });
const order = (list, newest = []) => rank(list, new Map(newest)).map((x) => x.repo);
assert.deepEqual(order([a('o/a', 4), a('o/b', 3), a('o/c', 2, 1), a('o/d', 1)], [['o/a', 9]]), ['o/d', 'o/c', 'o/b', 'o/a']);
assert.deepEqual(order([a('o/a', 2, 1), a('o/b', 2, 5)], [['o/a', 9]]), ['o/b', 'o/a']);
assert.deepEqual(order([a('o/a', 2, 2), a('O/B', 2, 2), a('o/c', 2, 2)], [['o/b', 9], ['o/c', 5]]), ['O/B', 'o/c', 'o/a']);
assert.deepEqual(order([a('o/a', 1, 1), a('o/b', 1, 7)], [['o/a', 9]]), ['o/a', 'o/b'], 'moving counts only in group 2');
assert.deepEqual(order([a('o/c', 3), a('O/b', 3), a('o/a', 3)]), ['o/a', 'O/b', 'o/c']);

const event = (kind, repo, time) => ({ kind, repo, time });
const first = newestEvents(new Map(), [event('ready', 'O/A', '2026-12-12T10:00:00Z'), event('paused', null, '2026-12-12T11:00:00Z'), event('shipped', 'o/b', 'soon')]);
assert.deepEqual([...first], [['o/a', Date.parse('2026-12-12T10:00:00Z')]]);
const later = newestEvents(first, [event('stop', 'o/a', '2026-12-12T12:00:00Z'), event('stop', 'o/a', '2026-12-12T09:00:00Z')]);
assert.equal(later.get('o/a'), Date.parse('2026-12-12T12:00:00Z'));
assert.equal(first.get('o/a'), Date.parse('2026-12-12T10:00:00Z'));
JS
}

@test "map page: the order changes only when a repo changes group, and never while a line is held" {
  page <<'JS'
const assert = require('node:assert');
const none = new Map();
const repos = (groups) => Object.entries(groups).map(([repo, g]) => ({ repo, group: Math.floor(g), moving: Math.round((g % 1) * 10) }));
const names = ({ lines, quiet }) => `${lines.join('')}|${quiet.join('')}`;
const start = arrange(null, repos({ a: 4, b: 2.1, c: 2.3, d: 3 }), none, false);
assert.equal(names(start), 'cbd|a');
const step = (before, groups, held = false, newest = none) => arrange(before, repos(groups), newest, held);
// Counts and events inside a group move nothing.
assert.equal(names(step(start, { a: 4, b: 2.9, c: 2.3, d: 3 }, false, new Map([['b', 9]]))), 'cbd|a');
assert.equal(names(step(start, { a: 1, b: 2.9, c: 2.3, d: 3 })), 'abcd|');
// Held: nothing moves, and letting go does what was due.
const held = step(start, { a: 1, b: 2.9, c: 4, d: 3 }, true);
assert.equal(names(held), 'cbd|a');
assert.equal(names(step(held, { a: 1, b: 2.9, c: 4, d: 3 })), 'abd|c');
// There and back while held leaves nothing due.
assert.equal(names(step(held, { a: 4, b: 2.9, c: 2.3, d: 3 })), 'cbd|a');
// A page that opens held still sorts.
assert.equal(names(step(null, { a: 4, b: 1 }, true)), 'b|a');
// Repos that come and go.
assert.equal(names(step(start, { a: 4, b: 2.9, d: 3 })), 'bd|a');
const added = step(start, { a: 4, b: 2.1, c: 2.3, d: 3, e: 1 }, true);
assert.equal(names(added), 'cbd|ae');
assert.equal(names(step(added, { a: 4, b: 2.1, c: 2.3, d: 3, e: 1 }, true)), 'cbd|ae');
assert.equal(names(step(added, { a: 4, b: 2.1, c: 2.3, d: 3, e: 1 })), 'ecbd|a');
const gone = step(start, { a: 4, b: 2.1, d: 3 }, true);
assert.equal(names(step(gone, { a: 4, b: 2.1, c: 2.3, d: 3 })), 'cbd|a');
// The page empties the groups when the first events come after the first snapshot.
start.groups.clear();
assert.equal(names(step(start, { a: 4, b: 3, d: 3, c: 3 }, false, new Map([['d', 9]]))), 'dbc|a');
assert.equal(names(step(null, { b: 4, a: 4 })), '|ab');
assert.equal(names(step(null, {})), '|');
JS
}

@test "map page: the first six lines have colours of their own, and keep them" {
  page <<'JS'
const assert = require('node:assert');
const abc = [...'abcdefghijkl'];
const own = (lines, given) => {
  const top = lines.slice(0, COLOURS).map((n) => given.get(n));
  assert.equal(new Set(top).size, top.length, JSON.stringify([...given]));
  for (const n of lines) assert(Number.isInteger(given.get(n)) && given.get(n) >= 0 && given.get(n) < COLOURS);
};
for (let n = 0; n <= 12; n++) own(abc.slice(0, n), giveColours(abc.slice(0, n), new Map()));
const before = giveColours(abc.slice(0, 8), new Map());
assert.deepEqual(giveColours(abc.slice(0, 8), before), before);
const turned = giveColours([...'fedcba'], before);
for (const n of 'abcdef') assert.equal(turned.get(n), before.get(n));
const up = [...'gabcdefh'];
own(up, giveColours(up, before)); // g comes up from past the sixth
own([...'bcdefgh'], giveColours([...'bcdefgh'], before)); // a left
// A quiet repo has no colour to keep, and gets one with its line.
const two = (a) => [{ repo: 'a', group: a, moving: 0 }, { repo: 'b', group: 3, moving: 0 }];
const quiet = arrange(null, two(4), new Map(), false);
assert.deepEqual([quiet.colours.has('a'), quiet.colours.get('b')], [false, 0]);
const line = arrange(quiet, two(1), new Map(), false);
assert.deepEqual([line.colours.get('a'), line.colours.get('b')], [1, 0]);
JS
  run grep -cE '^\.line[0-5] \{ --line: #[0-9a-f]{6}; \}$' "$REPO_ROOT/map/internal/page/map.css"
  [ "$output" = 6 ]
}

@test "map page: a click holds a line, and a second one lets go" {
  page <<'JS'
const assert = require('node:assert');
const own = { selected: 'a', held: false }; // the page's own pick
assert.deepEqual(clicked(own, 'a'), { selected: 'a', held: true });
assert.deepEqual(clicked({ selected: 'a', held: true }, 'a'), { selected: 'a', held: false });
assert.deepEqual(clicked({ selected: 'a', held: true }, 'b'), { selected: 'b', held: true });
assert.deepEqual(clicked(own, 'b'), { selected: 'b', held: true });
JS
}

@test "map page: why a car is parked, in plain words" {
  page <<'JS'
const assert = require('node:assert');
const words = {
  'CI: image failure': 'CI failed: image',
  'CI: go (macos-latest) is failure': 'CI failed: go (macos-latest)',
  'CI: test is failure/success': 'CI failed: test',
  'CI: test is cancelled/pending': 'CI was cancelled: test',
  'CI: test startup_failure': 'CI failed: test',
  'CI: test error': 'CI failed: test',
  'CI: test timed_out': 'CI timed out: test',
  'CI: test action_required': 'CI needs your action: test',
  'CI: test is pending/success': 'CI is still running: test',
  'CI: test is skipped': 'CI was skipped: test',
  'CI: test is neutral': 'CI gave no result: test',
  'CI: test is stale': 'CI is out of date: test',
  'CI: test is strange': 'CI: test is strange',
  'CI: build and test has not run': "CI hasn't run: build and test",
  'hopper item is Needs you, not In review': 'Its item is Needs you, not In review',
  'touches .github/workflows/ci.yml': 'Touches .github/workflows/ci.yml, which trains never carry',
  'label do-not-merge': 'Has the label do-not-merge',
  'marker DO NOT MERGE': 'Its text says DO NOT MERGE',
  'review: no rex-pair review found for hopper-app-37': 'Review: no rex-pair review found for hopper-app-37',
  'closes several hopper issues': 'Closes several hopper issues',
  draft: 'Still a draft',
  'from a fork': 'Comes from a fork',
  'conflicts with the default branch': 'Conflicts with the default branch',
  'Dependabot major version bump (or a title hopper cannot read)': "A major Dependabot bump, or a title hopper can't read",
  'GitHub is still checking whether it merges': 'GitHub is still checking whether it merges',
  'db/001.sql adds a DROP': 'db/001.sql adds a DROP',
};
for (const [reason, plain] of Object.entries(words)) assert.equal(plainReason(reason), plain);
assert.deepEqual(plainReasons(['draft', 'CI: test failure', 'CI: test is failure/success']), ['Still a draft', 'CI failed: test']);
assert.deepEqual(plainReasons([]), []);
JS
}
