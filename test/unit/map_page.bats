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
