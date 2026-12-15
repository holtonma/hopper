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
const [github, here] = map.zones;
for (const line of map.lines) {
  let before = 0;
  for (const s of line.stations) {
    const p = pointAt(line, s.distance);
    assert(Math.abs(p.x - s.x) < 0.01 && Math.abs(p.y - line.y) < 0.01, s.name);
    assert.equal(Math.abs(p.angle), line.right > 0 ? 0 : 180);
    assert(s.distance > before);
    before = s.distance;
  }
  const where = line.stations.map((s) => (inside(here, s.x) ? 'here' : inside(github, s.x) ? 'github' : 'production'));
  assert.deepEqual(where, ['here', 'here', 'here', 'github', 'github', 'production', 'production', 'production']);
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
assert.deepEqual(words(0, 23, 9, 1, 0), ['0 ready for a lane', '23 waiting for your answer', '9 your own tasks', '1 waiting for the store release']);
assert.deepEqual(words(4, 1, 1, 2, 3), ['4 ready for a lane', '1 waiting for your answer', '1 your own task', '2 waiting for the store release', "3 won't be done"]);
assert.deepEqual(words(2, 0, 0, 0, 0), ['2 ready for a lane']);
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

@test "map page: how the last train ended, in plain words (#157)" {
  page <<'JS'
const assert = require('node:assert');
const now = Date.parse('2026-12-12T15:00:00Z');
const words = (status, more) => lastTrainWords({ status, when: '2026-12-12T09:05:00Z', ...more }, now);
const off = (cause) => words('abandoned', { cause });
assert.deepEqual(words('shipped'), { said: 'shipped', text: 'Last train: shipped, 09:05.', tone: 'go' });
assert.deepEqual(words('reverted'), { said: 'reverted', text: 'Last train: reverted, 09:05.', tone: 'stop' });
assert.deepEqual(words('revert-failed'), { said: 'revert failed', text: 'Last train: revert failed, 09:05. It needs you.', tone: 'stop' });
// Called off before its merge: nothing is broken, so it is grey.
assert.deepEqual(off('review'), { said: 'sent back in review', text: 'Last train: sent back in review, 09:05. Nothing merged.', tone: 'muted' });
assert.equal(off('ci').text, 'Last train: CI failed, 09:05. Nothing merged.');
assert.equal(off('car-changed').text, 'Last train: called off, a car changed, 09:05. Nothing merged.');
assert.equal(off('base-moved').text, 'Last train: called off, the default branch moved, 09:05. Nothing merged.');
for (const cause of ['conductor', null, undefined, 'toString']) assert.equal(off(cause).text, 'Last train: called off, 09:05. Nothing merged.');
for (const cause of ['review', 'ci', 'car-changed', 'base-moved', null]) assert.equal(off(cause).tone, 'muted');
assert.equal(words('shipped', { when: '2026-12-11T22:10:00Z' }).text, 'Last train: shipped, Dec 11 22:10.');
assert.equal(words('shipped', { when: null }).text, 'Last train: shipped.');
assert.deepEqual(words('paint'), { said: 'paint', text: 'Last train: paint, 09:05.', tone: 'muted' });
// Nothing was deployed (#86).
assert.equal(words('shipped', { when: null, merge_only: true }).text, 'Last train: merged.');
assert.equal(words('reverted', { when: null, merge_only: true }).text, 'Last train: reverted.');
JS
}

@test "map page: what is live and where, with the path of a Pages site (#157)" {
  page <<'JS'
const assert = require('node:assert');
const site = (address, host = 'x') => siteOf({ host, version_url: address });
assert.equal(site('https://o.github.io/hopper/version'), 'o.github.io/hopper');
assert.equal(site('https://o.github.io/hopper/version.json?x=/a/b#/c'), 'o.github.io/hopper');
assert.equal(site('https://o.github.io/hopper/version/'), 'o.github.io/hopper');
assert.equal(site('https://app.example.com/version'), 'app.example.com');
assert.equal(site('https://app.example.com'), 'app.example.com');
assert.equal(site('https:///version', null), 'live site'); // URL() would read the host "version"
assert.equal(site('nonsense'), 'live site');
const to = { host: 'o.github.io', version_url: 'https://o.github.io/hopper/version', commit: '3ea3f82aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' };
assert.equal(liveWords(to), 'Live: 3ea3f82 at o.github.io/hopper');
assert.equal(liveWords({ ...to, commit: null }), 'Live: unknown commit at o.github.io/hopper');
assert.equal(liveWords(to, 13), 'Live: 3ea3f82 at o.github.io/…');
JS
}

@test "map page: the zone on the map's own machine has its name (#157)" {
  page <<'JS'
const assert = require('node:assert');
const named = (machine) => layout(1, machine).zones.map((z) => [z.kind, z.name]);
assert.deepEqual(named('box'), [['github', 'GitHub'], ['here', 'box']]);
assert.deepEqual(named('box.local')[1], ['here', 'box']);
for (const none of [undefined, null, '', '.local', ' ']) assert.deepEqual(named(none)[1], ['here', 'This machine']);
assert.deepEqual(named('GitHub')[1], ['here', 'GitHub']);
assert.equal(named('a'.repeat(30))[1][1], `${'a'.repeat(23)}…`);
JS
}

@test "map page: the events list leaves out the frequent kinds, by kind and not by notify" {
  page <<'JS'
const assert = require('node:assert');
const quiet = ['stop', 'ready', 'claimed', 'queued', 'started', 'in-review', 'busy', 'idle'];
const loud = ['assembled', 'merging', 'shipped', 'bumped', 'reverted', 'revert-failed', 'push-refused', 'stopped', 'post-deploy-failed', 'parked', 'abandoned', 'paused', 'continued', 'resumed'];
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

@test "map page: cars that left with a train are not at the platform, also on a first load (#111)" {
  page <<'JS'
const assert = require('node:assert');
const platform = { checked_at: '2026-12-12T10:00:00Z', ready: [{ pr: 1 }, { pr: 2 }, { pr: 3 }], parked: [{ pr: 4 }, { pr: 5 }] };
const past = (status, when = '2026-12-12T11:00:00Z') => ({ id: 'a', status, when, cars: [1, 2, 4] });
const left = (more) => {
  const repo = { platform, train: null, last_train: null, ...more };
  return [waitingCars(repo).map((c) => c.pr), parkedCars(repo).map((c) => c.pr)];
};
assert.deepEqual(left({}), [[1, 2, 3], [4, 5]]);
// A PR is in one place only, also when the last check parked a car of the open train.
assert.deepEqual(left({ train: { id: 'b', cars: [{ pr: 3 }, { pr: 5 }] } }), [[1, 2], [4]]);
assert.deepEqual(left({ last_train: past('shipped') }), [[3], [5]]);
// A newer check knows better: a car reverted by hand can be ready again.
assert.deepEqual(left({ last_train: past('shipped', '2026-12-12T09:00:00Z') }), [[1, 2, 3], [4, 5]]);
assert.deepEqual(left({ last_train: past('reverted') }), [[1, 2, 3], [4, 5]]);
JS
}

@test "map page: a car's words: its title, its numbers and its state (#111)" {
  page <<'JS'
const assert = require('node:assert');
const train = { id: '20261213-3', phase: 'ci', working: true, cars: [{ pr: 379 }] };
const words = (car, more, known = true) => carWords({ repo: 'O/App', train: null, assembling: null, platform: { parked: [] }, ...more }, car, known);
const page = { pr: 379, title: 'A page for pool runners', item: 'o/app#349' };
const bump = { pr: 145, title: 'Bump puma from 7.2.4 to 8.1.4', item: 'o/app#145' };
assert.deepEqual(words(page), { title: page.title, detail: 'PR #379 for issue #349 · ready, waiting for the next train' });
assert.deepEqual(words({ ...bump, reasons: ['major version bump', 'draft'] }), { title: bump.title, detail: 'PR #145 · parked: major version bump; Still a draft' });
const on = (more, known) => words(page, { train: { ...train, ...more } }, known).detail;
assert.equal(on({}), 'PR #379 for issue #349 · on train 20261213-3, at CI');
assert.equal(on({ working: false }), 'PR #379 for issue #349 · on train 20261213-3, at CI, waiting');
assert.equal(on({ working: false }, false), 'PR #379 for issue #349 · on train 20261213-3, at CI');
assert.equal(on({ phase: 'revert' }), 'PR #379 for issue #349 · on train 20261213-3: revert');
assert.equal(words(page, { train: { ...train, phase: 'assembled', working: false }, platform: { parked: [{ pr: 379, reasons: ['draft'] }] } }).detail,
  'PR #379 for issue #349 · on train 20261213-3, at Platform, waiting · no longer ready: Still a draft');
const assembling = { id: '20261213-4', since: null, testing: [379] };
assert.equal(words(page, { assembling }).detail, 'PR #379 for issue #349 · ready, being tested for train 20261213-4');
assert.equal(words(page, { assembling }, false).detail, 'PR #379 for issue #349 · ready, waiting for the next train');
assert.equal(words(page, { assembling: { ...assembling, testing: [] } }).detail, 'PR #379 for issue #349 · ready, waiting for the next train');
assert.deepEqual(words({ pr: 7, title: null, item: null }), { title: null, detail: 'PR #7 · ready, waiting for the next train' });
assert.equal(words({ pr: 7, title: null, item: 'o/else#3' }).detail, 'PR #7 for issue o/else#3 · ready, waiting for the next train');
JS
}

@test "map page: the time at a station, and a train that waits says so (#111)" {
  page <<'JS'
const assert = require('node:assert');
const now = Date.parse('2026-12-12T15:00:00Z');
const past = (minute) => new Date(now - minute * 60000).toISOString();
assert.deepEqual([0, 0.9, 1, 6.9, 59, 60, 125, -3].map((m) => minutes(past(m), now)),
  ['under 1 min', 'under 1 min', '1 min', '6 min', '59 min', '1 h 0 min', '2 h 5 min', 'under 1 min']);
assert.deepEqual([null, undefined, 'x'].map((t) => minutes(t, now)), ['', '', '']);
const train = { id: 'a', phase: 'ci', since: past(6), working: true };
assert.equal(trainWords(train, now, true), 'CI · 6 min');
assert.equal(trainWords({ ...train, working: false }, now, true), 'CI · 6 min, waiting');
assert.equal(trainWords({ ...train, working: false }, now, false), 'CI · 6 min');
assert.equal(trainWords({ ...train, since: null }, now, true), 'CI');
assert.equal(assemblingWords({ id: '20261212-4', since: past(3) }, now), 'assembling 20261212-4 · 3 min');
JS
}

@test "map page: the track to each phase, the places of ready cars, and the tooltip at every edge (#111)" {
  page <<'JS'
const assert = require('node:assert');
const [line, other] = layout(2).lines;
const names = (phase) => Object.values(stretch(line, phase)).map((s) => s.name).join('-');
assert.deepEqual(Object.keys(PHASES).map((p) => `${p} ${names(p)}`), ['assembled Hopper-Platform', 'gate Hopper-Platform', 'review Platform-Review',
  'ci Review-CI', 'merge CI-Merge', 'deploy Merge-Deploy', 'verify Deploy-Verify', 'checks Deploy-Verify', 'revert Deploy-Verify', 'finish Verify-Terminus']);
assert.equal(names('paint'), 'Hopper-Platform');
for (const l of [line, other]) {
  const spots = berths(l, Array.from({ length: 9 }, (x, i) => ({ pr: i })));
  assert.equal(spots.get(0).x, l.stations[1].x);
  assert.equal(spots.get(5).x, l.stations[1].x - l.right * 65);
  assert.deepEqual(spots.get(8), spots.get(5));
}
const view = { width: 1000, height: 600 };
const at = (left, top) => tipPlace({ left, top, right: left + 10, bottom: top + 12 }, { width: 200, height: 50 }, view);
assert.deepEqual(at(500, 300), { left: 405, top: 250 });
assert.deepEqual(at(0, 300), { left: 8, top: 250 });
assert.deepEqual(at(990, 300), { left: 792, top: 250 });
assert.deepEqual(at(500, 20), { left: 405, top: 32 });
assert.deepEqual(at(500, 590), { left: 405, top: 540 });
assert.deepEqual(tipPlace({ left: 0, top: 20, right: 10, bottom: 32 }, { width: 400, height: 90 }, { width: 300, height: 100 }), { left: 8, top: 8 });
JS
}

@test "map page: nobody knows what works when the snapshot is old, stale or couldn't be read (#111)" {
  page <<'JS'
const assert = require('node:assert');
const known = (snap, problem = '', ms = 0) => livenessKnown({ last: snap && { at: 1000, snap: { age_seconds: 4, stale: false, ...snap } }, problem }, 1000 + ms);
assert.equal(known({}), true);
assert.equal(known({ board: { read_at: null, error: 'rate limit' } }), true);
assert.equal(known(null), false);
assert.equal(known({ stale: true }), false);
assert.equal(known({}, 'no answer'), false);
assert.equal(known({}, '', 196000), true);
assert.equal(known({}, '', 197000), false);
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
  repo: 'o/a', signal: 'go', train: null, assembling: null, last_train: null,
  platform: { checked_at: '2026-12-12T10:00:00Z', ready: Array.isArray(ready) ? ready : Array.from({ length: ready }, (x, i) => ({ pr: 50 + i })), parked },
  hopper: { queued: 0, in_progress: 0, in_review: 0, needs_you: 0, todo: { takeable: 0, held: { 'needs-owner': 0, 'owner-task': 0, 'store-release': 0, wontfix: 0, ...todo } }, ...hopper }, ...more,
});
const group = (repo) => of(repo).group;
for (const phase of ['assembled', 'deploy']) assert.equal(group({ train: { id: 't', phase, cars: [] } }), 1);
assert.equal(group({ assembling: { id: 't', since: null, testing: [] } }), 1);
assert.equal(group({ hopper: { in_progress: 1 } }), 2);
assert.equal(group({ hopper: { in_review: 1 } }), 2);
assert.equal(group({ ready: 1 }), 2);
assert.equal(group({ hopper: { in_review: 1 }, parked: [{ pr: 1, reasons: ['draft'] }] }), 2);
const counts = (repo) => { const { ready, active } = of(repo); return [ready, active]; };
assert.deepEqual(counts({ hopper: { in_progress: 2, in_review: 3 }, ready: 2 }), [2, 5]);
assert.deepEqual(counts({ ready: 1 }), [1, 0]);
for (const repo of [{ hopper: { queued: 1 } }, { hopper: { needs_you: 1 } }, { todo: { 'needs-owner': 1 } }, { todo: { 'owner-task': 1 } },
  { parked: [{ pr: 1, reasons: ['draft'] }] }, { last_train: { id: 't', status: 'revert-failed' } }]) assert.equal(group(repo), 3, JSON.stringify(repo));
assert.equal(group(), 4);
// Cars that left with the last train, since the last check.
const shipped = { last_train: { id: 't', status: 'shipped', when: '2026-12-12T11:00:00Z', cars: [1, 50] } };
assert.equal(group({ ...shipped, ready: 1, parked: [{ pr: 1, reasons: ['draft'] }] }), 4);
assert.equal(group({ ...shipped, ready: 2 }), 2);
assert.deepEqual(counts({ ...shipped, ready: 2 }), [1, 0]);
assert.equal(group({ todo: { 'store-release': 2, wontfix: 1 } }), 4);
assert.equal(group({ hopper: { todo: { takeable: 9 } } }), 4);
assert.equal(group({ last_train: { id: 't', status: 'shipped', when: null, cars: [] } }), 4);
assert.equal(group({ signal: 'stop' }), 4);
assert.equal(group({ signal: 'stop', hopper: { queued: 1 } }), 3);
JS
}

@test "map page: ready cars rank a repo before its board items do, whatever issues they close" {
  page <<'JS'
const assert = require('node:assert');
const of = (repo, items, hopper) => activityOf({
  repo, signal: 'go', train: null, assembling: null, last_train: null,
  platform: { checked_at: null, ready: items.map((item, i) => ({ pr: 7 + i, item })), parked: [] },
  hopper: { queued: 0, in_progress: 0, in_review: 0, needs_you: 0, todo: {}, ...hopper },
});
const newest = new Map([['o/a', 9]]);
const order = (...list) => rank(list, newest).map((x) => x.repo);
// A ready car for an issue in another repo counts for the repo whose PR it is.
const busy = of('o/a', [], { in_review: 2 });
assert.deepEqual(order(busy, of('o/z', ['o/else#3'], { in_review: 1 })), ['o/z', 'o/a']);
assert.equal(of('o/z', ['o/else#3']).group, 2);
// Two ready cars that close the same issue are two cars, next to an item in review that has none.
const fewer = of('o/a', ['o/a#1'], { in_progress: 4, in_review: 5 });
const same = of('o/b', ['o/b#1', 'o/b#2'], { in_review: 1 });
for (const items of [['o/z#1', 'o/z#1'], ['O/Z#1', 'o/z#1'], ['o/z#1', 'o/z#2'], ['o/else#1', 'o/z#1'], [null, null]]) {
  assert.deepEqual(order(fewer, same, of('o/z', items, { in_review: 2 })), ['o/z', 'o/b', 'o/a'], String(items));
}
JS
}

@test "map page: the busiest repo is first, ties go by name or by the newest event" {
  page <<'JS'
const assert = require('node:assert');
const a = (repo, group, ready = 0, active = 0) => ({ repo, group, ready, active });
const order = (list, newest = []) => rank(list, new Map(newest)).map((x) => x.repo);
assert.deepEqual(order([a('o/a', 4), a('o/b', 3), a('o/c', 2, 1), a('o/d', 1)], [['o/a', 9]]), ['o/d', 'o/c', 'o/b', 'o/a']);
// Work moving: ready cars, then active items, then the name. Events don't matter.
assert.deepEqual(order([a('o/a', 2, 1, 9), a('o/b', 2, 2, 0)], [['o/a', 9]]), ['o/b', 'o/a']);
assert.deepEqual(order([a('o/a', 2, 1, 1), a('o/b', 2, 1, 5)], [['o/a', 9]]), ['o/b', 'o/a']);
assert.deepEqual(order([a('o/c', 2, 1, 2), a('O/B', 2, 1, 2), a('o/a', 2, 1, 2)], [['o/c', 9], ['o/b', 5]]), ['o/a', 'O/B', 'o/c']);
// The other groups: the newest event, then the name. Counts don't matter.
for (const group of [1, 3, 4]) {
  assert.deepEqual(order([a('o/a', group), a('O/B', group), a('o/c', group)], [['o/b', 9], ['o/c', 5]]), ['O/B', 'o/c', 'o/a']);
}
assert.deepEqual(order([a('o/a', 1, 1, 1), a('o/b', 1, 7, 7)], [['o/a', 9]]), ['o/a', 'o/b']);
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
const repos = (groups) => Object.entries(groups).map(([repo, g]) => ({ repo, group: Math.floor(g), ready: 0, active: Math.round((g % 1) * 10) }));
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
const two = (a) => [{ repo: 'a', group: a, ready: 0, active: 0 }, { repo: 'b', group: 3, ready: 0, active: 0 }];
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
const none = [{ repo: 'o/two', train: null, last_train: null }, { repo: 'O/App', train: null, assembling: { id: '20261212-1', since: null, testing: [302] }, last_train: { id: '20261211-9' }, hopper: { queued: 2 },
  platform: { ready: [{ pr: 302, title: 'Two', item: 'O/App#2', url: 'u' }], parked: [] } }];
let repos = applyEvent(none, assembled);
assert.deepEqual(repos[1], { ...none[1], assembling: null, train: { id: '20261212-1', phase: 'assembled', since: null, working: false, release_pr: 900,
  cars: [{ pr: 301, title: null, item: null, url: null }, { pr: 302, title: 'Two', item: 'O/App#2', url: 'u' }] } });
assert.equal(repos[0], none[0]);
assert.equal(none[1].train, null);
assert.equal(applyEvent(repos, assembled), repos);
const phase = (event) => {
  repos = applyEvent(repos, event);
  return repos[1].train.phase;
};
assert.equal(phase(stop('ci')), 'ci');
assert.equal(applyEvent(repos, stop('ci')), repos);
assert.equal(phase({ ...merging, time: '2026-12-12T15:00:00Z' }), 'merge');
assert.equal(repos[1].train.since, '2026-12-12T15:00:00Z');
assert.equal(repos[1].train.working, false); // only a snapshot says that it is worked on
assert.equal(phase(stop('paint')), 'paint');
assert.equal(phase(shipped), 'finish');
assert.deepEqual(repos[1].train.cars.map((car) => car.pr), [301, 302]);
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
  { ...stop('verify'), text: null }, { kind: 'bumped', repo: 'o/app', text: 'x', train: '20261212-1' }, { kind: 'toString', repo: 'o/app', train: '20261212-1' },
  { kind: 'busy', repo: 'o/app', text: 'train 20261212-1: departing', train: '20261212-1' }, { kind: 'idle', repo: 'o/app', text: 'x', train: '20261212-1' }, {}]) same(repos, other);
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

const list = (phase, more) => [{ repo: 'o/app', assembling: null, last_train: null, train: phase && { id: '20261212-1', phase, working: false, cars: [301], release_pr: 900, ...more } }];
const snap = (phase, ago = 600, more = {}) => ({ generated_at: new Date(now - ago * 1000).toISOString(), repos: list(phase, more) });
const shown = pageRepos();
shown.asked();
let repos = shown.got(snap('ci'), 'today');
assert.deepEqual(repos, list('ci'));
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
assert.deepEqual(shown.got(snap('ci'), 'tomorrow'), list('ci'));

// An event that comes while a snapshot is under way isn't undone by it.
shown.asked();
repos = shown.moved(list('ci'), [at(stop('merge'), 1)], now);
assert.equal(shown.got(snap('ci'), 'tomorrow')[0].train.phase, 'merge');
shown.asked();
assert.deepEqual(shown.got(snap('ci'), 'tomorrow'), list('ci'));

// What a snapshot knows already isn't replayed over it: here the merge was refused, and the train
// went back to ci without an event, and then the process ended (#111).
const since = new Date(now - 5000).toISOString();
const back = snap('ci', 4, { since });
for (const first of [true, false]) {
  const page = pageRepos();
  page.asked();
  const replay = [at(stop('ci'), 60), at(stop('merge'), 10), at(merging, 10)];
  // Under way, or after a reconnect.
  if (first) page.moved([], replay, now);
  let after = page.got(back, 'today');
  after = page.moved(after, replay, now);
  assert.deepEqual(after, back.repos);
}
// In the snapshot's own second hopper may have been faster or slower. The next snapshot knows.
const page = pageRepos();
page.asked();
let after = page.moved(page.got(back, 'today'), [at(stop('merge'), 4)], now);
assert.equal(after[0].train.phase, 'merge');
assert.equal(after[0].train.working, false);
page.asked();
assert.deepEqual(page.got(snap('ci', 3, { since }), 'today'), back.repos);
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
  constructor(tag) { Object.assign(this, { tag, parent: null, children: [], attrs: {}, text: '', heard: {}, hidden: false, style: {}, classList: { toggle() {} }, origin: 'https://github.com/holtonma/hopper' }); }
  get textContent() { return this.text + this.children.map((c) => (c instanceof El ? c.textContent : String(c))).join(''); }
  set textContent(text) { this.drop(); this.text = String(text); }
  drop() { for (const c of this.children) if (c instanceof El) c.parent = null; this.children = []; }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  getAttribute(name) { return this.attrs[name] ?? null; }
  append(...more) { for (const c of more) if (c instanceof El) c.parent = this; this.children.push(...more); }
  replaceChildren(...all) { if (document.activeElement && this.contains(document.activeElement)) document.activeElement = null; this.text = ''; this.drop(); this.append(...all); }
  contains(el) { for (let at = el; at; at = at.parent) if (at === this) return true; return false; }
  closest() { for (let at = this; at; at = at.parent) if (at.attrs['data-key']) return at; return null; }
  all(test) { return this.children.filter((c) => c instanceof El).flatMap((c) => [...(test(c) ? [c] : []), ...c.all(test)]); }
  querySelectorAll() { return this.all((c) => c.attrs['data-key'] || c.tag === 'a'); }
  matches() { return true; }
  getBoundingClientRect() {
    const [, x, y] = /translate\\((\\S+) (\\S+)\\)/.exec(this.attrs.transform || '') || [0, 100, 100];
    return { left: Number(x), top: Number(y), right: Number(x) + 10, bottom: Number(y) + 10, width: 200, height: 40 };
  }
  focus() { document.activeElement = this; root.say('focusin', { target: this }); }
  addEventListener(name, act) { this.heard[name] = act; }
  say(name, event) { if (this.heard[name]) this.heard[name](event); }
  remove() { if (this.parent) this.parent.children = this.parent.children.filter((c) => c !== this); this.parent = null; }
}
const ids = {};
const root = new El('svg');
const page = new El('document');
globalThis.document = { hidden: false, activeElement: null, documentElement: { clientWidth: 1000, clientHeight: 600 }, addEventListener: (name, act) => page.addEventListener(name, act),
  getElementById: (id) => {
    if (!ids[id]) {
      ids[id] = new El(id);
      if (['board', 'trains', 'bumps'].includes(id)) root.append(ids[id]);
    }
    return ids[id];
  },
  querySelector: () => root, createElement: (tag) => new El(tag), createElementNS: (ns, tag) => new El(tag) };
globalThis.addEventListener = () => {};
const motion = { matches: true }; // prefers-reduced-motion
const turned = []; // what the page does when the phone is turned
const narrow = { matches: false, addEventListener: (name, act) => turned.push(act) };
globalThis.matchMedia = (query) => (query.includes('max-width') ? narrow : motion);
let frames = [];
globalThis.requestAnimationFrame = (act) => frames.push(act);
globalThis.cancelAnimationFrame = () => {};
Object.defineProperty(globalThis, 'performance', { value: { now: () => time - start } });
// The next frame, after these milliseconds.
const draws = (ms) => {
  time += ms;
  const due = frames;
  frames = [];
  due.forEach((act) => act(time - start));
};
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
const car = (pr, more) => ({ pr, title: 'Car ' + pr, item: 'o/app#' + (pr - 300), url: 'https://github.com/o/app/pull/' + pr, ...more });
const snap = (phase, more = {}, top = {}) => ({ v: 2, generated_at: new Date(time - 1000).toISOString(), age_seconds: 0, stale: false, error: null, ...top, repos: [{ repo: 'o/app', enabled: true, signal: 'go', window: null, budget: null, lanes: [],
  hopper: { queued: 0, in_progress: 0, in_review: 0, needs_you: 0, next: [], todo: { takeable: 0, held: {} } }, platform: { checked_at: null, ready: [], parked: [] },
  train: phase && { id: '20261212-1', phase, since: new Date(start - 360000).toISOString(), working: false, cars: [car(301)], release_pr: 900 }, assembling: null, last_train: null, destination: null, ...more }] });
const onMap = (name) => root.all((el) => (el.attrs.class || '').split(' ').includes(name));
const carOn = (pr) => root.all((el) => el.attrs['data-key'] === 'car o/app ' + pr);
const tipWords = () => (ids.tip.hidden ? null : ids.tip.children.map((c) => c.textContent));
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

@test "map page: a device that is no longer let in says so, though the 401 is a page and not JSON (#40)" {
  browser <<'JS'
globalThis.location = { port: '7899' };
await reply('/events.json', { end: 5, events: [], reset: false });
asked.splice(asked.findIndex((a) => a.url === '/snapshot.json'), 1)[0]
  .done({ ok: false, status: 401, json: async () => JSON.parse('<!doctype html>') });
await settle();
everySecond();
assert.match(ids.why.textContent, /this device is no longer let in; open the link that hopper map --link --port 7899 prints/);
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

@test "map page: a snapshot of another format isn't drawn, and the light says to reload (#111)" {
  browser <<'JS'
await reply('/snapshot.json', { ...snap('ci'), v: 3 });
assert.deepEqual(repos, []);
await pass(1);
assert.match(ids.why.textContent, /Reload/);
JS
}

@test "map page: the tooltip opens on hover and focus, closes with Escape, and survives a redraw (#111)" {
  browser <<'JS'
const platform = { checked_at: null, ready: [car(302, { title: '<img src=x> & "two"' }), car(303, { title: null, url: 'x:y' })], parked: [] };
await reply('/snapshot.json', snap(null, { platform }));
assert.equal(tipWords(), null);
const [two] = carOn(302);
const words = ['<img src=x> & "two"', 'PR #302 for issue #2 · ready, waiting for the next train'];
assert.equal(two.attrs.href, 'https://github.com/o/app/pull/302');
assert.equal(two.attrs['aria-label'], words.join(', '));
assert.equal(root.all((el) => el.tag === 'title').length, 0);
root.say('pointerover', { target: two.children[0] });
assert.deepEqual(tipWords(), words);
assert.equal(ids.tip.style.top, '60px');
root.say('pointerout', { relatedTarget: two });
root.say('pointerout', { relatedTarget: ids.tip.children[0] });
assert.deepEqual(tipWords(), words);
ids.tip.say('pointerleave', { relatedTarget: root });
assert.equal(tipWords(), null);

// A car without a GitHub address can be reached by keyboard too.
const [three] = carOn(303);
assert.deepEqual([three.attrs.href, three.attrs.role, three.attrs.tabindex], [undefined, 'img', '0']);
three.focus();
assert.deepEqual(tipWords(), ['PR #303 for issue #3 · ready, waiting for the next train']);
draw();
assert.notEqual(carOn(303)[0], three);
assert.equal(document.activeElement, carOn(303)[0]);
assert.deepEqual(tipWords(), ['PR #303 for issue #3 · ready, waiting for the next train']);
page.say('keydown', { key: 'a' });
assert.notEqual(tipWords(), null);
page.say('keydown', { key: 'Escape' });
assert.equal(tipWords(), null);
draw();
assert.equal(document.activeElement, carOn(303)[0]);
assert.equal(tipWords(), null);
// The car is gone, and so is its tooltip.
root.say('pointerover', { target: carOn(302)[0] });
show(snap(null).repos);
assert.equal(tipWords(), null);
JS
}

@test "map page: the card lists every ready, parked and travelling car by title (#111)" {
  browser <<'JS'
const many = Array.from({ length: 12 }, (x, i) => car(301 + i));
const platform = { checked_at: null, ready: [car(301), ...Array.from({ length: 9 }, (x, i) => car(321 + i))], parked: [{ ...car(340), reasons: ['draft'] }, { ...car(312), reasons: ['no longer'] }] };
const it = snap('ci', { platform });
it.repos[0].train.cars = many;
await reply('/snapshot.json', it);
const lines = ids.card.all((el) => el.tag === 'li').map((el) => el.textContent).filter((words) => words.startsWith('#'));
assert.deepEqual(lines, [...many.slice(0, 11).map((c) => `#${c.pr} ${c.title}`), '#312 Car 312 · no longer ready: no longer', ...platform.ready.slice(1).map((c) => `#${c.pr} ${c.title}`), '#340 Car 340 · Still a draft']);
assert.match(ids.trains.textContent, /train 20261212-1 \+4CI · 6 min, waiting/);
assert.equal(carOn(301).length, 1);
assert.equal(carOn(312).length, 0); // behind the +4, and not on the siding

// Trains were turned off, with this one still out: it is listed, and the platform isn't.
it.repos[0].enabled = false;
it.repos[0].signal = 'off';
it.repos[0].platform = { checked_at: null, ready: [], parked: [] };
show(it.repos);
assert.deepEqual(ids.card.all((el) => el.tag === 'li').map((el) => el.textContent).filter((words) => words.startsWith('#')), many.map((c) => `#${c.pr} ${c.title}`));
assert.match(ids.card.textContent, /Trains off.*Train 20261212-1: CI/);
assert.doesNotMatch(ids.card.textContent, /at the platform/);
JS
}

@test "map page: only what a process works on moves, and only while the data is fresh (#111)" {
  browser <<'JS'
const platform = { checked_at: null, ready: [car(302)], parked: [] };
const at = (working, top) => {
  const it = snap('ci', { platform }, top);
  it.repos[0].train.working = working;
  return it;
};
const moving = () => [onMap('flow').length, onMap('pulse').length];
await reply('/snapshot.json', at(false));
await reply('/events.json', { end: 5, events: [], reset: false });
assert.deepEqual(moving(), [0, 0]);
assert.match(ids.trains.textContent, /CI · 6 min, waiting/);
await pass(60);
await reply('/snapshot.json', at(true));
await pass(1);
assert.deepEqual(moving(), [1, 1]);
assert.match(ids.trains.textContent, /CI · 7 min$/); // the time goes on by itself

// The same repos, but stale: nobody knows.
await pass(59);
await reply('/snapshot.json', at(true, { stale: true, error: 'it broke' }));
assert.deepEqual(moving(), [0, 0]); // at once, not at the next second
await pass(1);
assert.match(ids.trains.textContent, /CI · 8 min$/);
assert.match(carOn(301)[0].attrs['aria-label'], /at CI$/);
await pass(59);
await reply('/snapshot.json', at(true));
await pass(1);
assert.deepEqual(moving(), [1, 1]);
// The server can't be reached.
await pass(59);
asked.splice(asked.findIndex((a) => a.url === '/snapshot.json'), 1)[0].done({ ok: false, status: 502, json: async () => ({ error: 'no' }) });
await settle();
assert.deepEqual(moving(), [0, 0]);
await pass(60);
await reply('/snapshot.json', at(true));
assert.deepEqual(moving(), [1, 1]);
// No answer for too long.
await pass(202);
assert.deepEqual(moving(), [0, 0]);
JS
}

@test "map page: an assembling repo says so, on the map, in the card and in the table (#111)" {
  browser <<'JS'
const platform = { checked_at: null, ready: [car(302), car(303)], parked: [] };
const assembling = { id: '20261212-2', since: new Date(start - 180000).toISOString(), testing: [302] };
await reply('/snapshot.json', snap(null, { platform, assembling }));
assert.equal(onMap('pulse').length, 1);
assert.equal(onMap('flow').length, 0);
assert.match(ids.board.textContent, /assembling 20261212-2 · 3 min/);
assert.match(ids.card.textContent, /No train out, assembling 20261212-2 · 3 min/);
assert.match(ids.departures.textContent, /20261212-2.*1assembling/);
assert.match(carOn(302)[0].attrs['aria-label'], /ready, being tested for train 20261212-2$/);
assert.match(carOn(303)[0].attrs['aria-label'], /ready, waiting for the next train$/);

// The one under test can be behind the +N: the card says which it is.
const ready = Array.from({ length: 7 }, (x, i) => car(301 + i));
const lines = () => ids.card.all((el) => el.tag === 'li').map((el) => el.textContent).filter((words) => words.startsWith('#'));
show(snap(null, { platform: { ...platform, ready }, assembling: { ...assembling, testing: [307] } }).repos);
assert.equal(carOn(307).length, 0);
assert.deepEqual(lines().slice(5), ['#306 Car 306', '#307 Car 307 · being tested for train 20261212-2']);
last.snap.stale = true;
draw();
assert.equal(lines()[6], '#307 Car 307');
JS
}

@test "map page: busy and idle events read the snapshot again, and change nothing themselves (#111)" {
  browser <<'JS'
await reply('/snapshot.json', snap('ci'));
await reply('/events.json', { end: 5, events: [], reset: false });
for (const kind of ['busy', 'idle']) {
  const before = repos;
  takeEvents([written(0, { kind, repo: 'o/app', ref: null, text: 'train 20261212-1: x', train: '20261212-1' })], { first: false, reset: false });
  assert.equal(repos, before);
  assert.equal(ids.events.children.length, 0);
  await pass(1);
  await reply('/snapshot.json', snap('ci'));
}
JS
}

@test "map page: cars slide onto the track, and a shipped train runs to the terminus (#111)" {
  browser <<'JS'
motion.matches = false;
const platform = { checked_at: new Date(start - 60000).toISOString(), ready: [car(301), car(302)], parked: [] };
await reply('/snapshot.json', snap(null, { platform }));
const spot = spots.get('o/app').get(302);
const place = (pr) => carOn(pr)[0].attrs.transform;
carOn(302)[0].focus();
page.say('keydown', { key: 'Escape' });
takeEvents([written(0, assembled)], { first: false, reset: false });
assert.equal(repos[0].train.cars[1].title, 'Car 302');
assert(place(302).startsWith(`translate(${spot.x} ${spot.y})`), place(302));
assert.equal(onMap('ready').length, 0);
// The focus went along, and the closed tooltip stayed closed.
assert.equal(document.activeElement, carOn(302)[0]);
assert.equal(tipWords(), null);
root.say('pointerover', { target: carOn(302)[0] });
const tipAt = ids.tip.style.left;
draws(10);
draws(700);
const half = place(302);
assert(!half.startsWith(`translate(${spot.x} ${spot.y})`));
assert.notEqual(ids.tip.style.left, tipAt); // the tooltip moves with its car
draw();
assert.equal(place(302), half); // a redraw doesn't start it again
draws(10);
draws(2000);
assert.equal(trains.get('o/app 20261212-1').boarding, null);

// It ships between two snapshots.
show(snap(null, { last_train: { id: '20261212-1', status: 'shipped', when: new Date(time).toISOString(), merge_only: false, cars: [301, 302] }, platform }).repos);
assert.equal(onMap('loco').length, 1);
assert.equal(onMap('ready').length, 0);
draws(10);
draws(700);
draw();
assert.equal(onMap('loco').length, 1);
draws(10);
draws(2000);
assert.equal(onMap('loco').length, 0);
assert.equal(trains.size, 0);
assert.equal(tipWords(), null);
draw();
assert.equal(onMap('loco').length, 0);
JS
}

@test "map page: nothing slides while nobody knows what is worked on (#111)" {
  browser <<'JS'
motion.matches = false;
const platform = { checked_at: new Date(start - 60000).toISOString(), ready: [car(302)], parked: [] };
const place = () => carOn(301)[0].attrs.transform;
const event = (what) => takeEvents([written(0, what)], { first: false, reset: false });
await reply('/snapshot.json', snap('ci', { platform }));
draws(0);
// While it slides, the next snapshot is stale: it goes to its place at once.
event(stop('merge'));
draws(10);
draws(700);
const half = place();
last.snap.stale = true;
draw();
draws(10);
const merge = place();
assert.notEqual(merge, half);
draws(700);
assert.equal(place(), merge);
// So do a train that moves meanwhile, and one that ships.
event(stop('deploy'));
draws(10);
const deploy = place();
assert.notEqual(deploy, merge);
draws(700);
assert.equal(place(), deploy);
show(snap(null, { platform, last_train: { id: '20261212-1', status: 'shipped', when: new Date(time).toISOString(), merge_only: false, cars: [301] } }).repos);
assert.equal(onMap('loco').length, 0);
// And a new train's cars don't slide from the platform.
takeEvents([written(0, { ...assembled, text: 'train 20261212-2: o/app#302', train: '20261212-2' })], { first: false, reset: false });
assert.equal(trains.get('o/app 20261212-2').boarding, null);
JS
}

@test "map page: with reduced motion nothing slides, and an abandoned train just goes (#111)" {
  browser <<'JS'
const platform = { checked_at: new Date(start - 60000).toISOString(), ready: [car(301), car(302)], parked: [] };
await reply('/snapshot.json', snap(null, { platform }));
takeEvents([written(0, assembled)], { first: false, reset: false });
assert.equal(trains.get('o/app 20261212-1').boarding, null);
const past = (status) => ({ id: '20261212-1', status, when: new Date(time).toISOString(), merge_only: false, cars: [301, 302] });
show(snap(null, { platform, last_train: past('shipped') }).repos);
assert.equal(onMap('loco').length, 0);
motion.matches = false;
show(snap('ci', { platform }).repos);
assert.equal(onMap('loco').length, 1);
show(snap(null, { platform, last_train: past('abandoned') }).repos);
assert.equal(onMap('loco').length, 0);
JS
  run grep -E '^@media \(prefers-reduced-motion: reduce\).*\.flow, \.pulse.*animation: none' "$REPO_ROOT/map/internal/page/map.css"
  assert_success
}

# Several repos, for the order of the lines.
REPOS="
const repoOf = (name, more) => ({ ...snap(null).repos[0], repo: 'o/' + name, ...more });
const work = (n) => ({ hopper: { ...snap(null).repos[0].hopper, in_progress: n } });
const queued = { hopper: { ...snap(null).repos[0].hopper, queued: 1 } };
const all = (...list) => ({ ...snap(null), repos: list });
const names = (list) => list.map((r) => r.repo.slice(2)).join('');
const order = () => names(lined) + '|' + names(repos.slice(lined.length));
const tab = (name) => ids.tabs.all((el) => el.attrs['data-key'] === 'o/' + name)[0];
const trainOf = (phase, more) => ({ train: { ...snap(phase).repos[0].train, ...more } });
const past = (status, cars = [301]) => ({ last_train: { id: '20261212-1', status, when: new Date(time).toISOString(), merge_only: false, cars } });
const six = (last) => [...'abcde'].map((n, i) => repoOf(n, work(9 - i))).concat(last);
"
several() { # the test's JavaScript on stdin
  {
    printf '%s' "$REPOS"
    cat
  } | browser
}

@test "map page: the busiest lines come first, quiet repos are only buttons, and counts move nothing (#71)" {
  several <<'JS'
await reply('/snapshot.json', all(repoOf('a'), repoOf('b', work(1)), repoOf('c', { signal: 'stop' }), repoOf('d', work(3))));
assert.equal(order(), 'db|ac');
assert.equal(onMap('repo').length, 2);
assert.equal(selected, 'o/d');
const [quiet] = ids.tabs.all((el) => el.attrs.id === 'quiet');
assert.equal(quiet.textContent, 'Quiet (2)ac · stopped');
assert.equal(tab('a').attrs.class, 'noline');
show(all(repoOf('a'), repoOf('b', work(8)), repoOf('c'), repoOf('d', work(3))).repos);
assert.equal(order(), 'db|ac');
show(all(repoOf('a', { assembling: { id: '20261212-2', since: null, testing: [] } }), repoOf('b', work(8)), repoOf('c'), repoOf('d', work(3))).repos);
assert.equal(order(), 'abd|c');
JS
}

@test "map page: a clicked line holds the order, and Escape closes the tooltip before it lets go (#71)" {
  several <<'JS'
const platform = { checked_at: null, ready: [car(302)], parked: [] };
await reply('/snapshot.json', all(repoOf('a', queued), repoOf('app', { platform })));
assert.equal(order(), 'appa|');
onMap('repo')[0].say('click', { target: { closest: () => ({}) } }); // a car's link
assert.equal(held, false);
onMap('repo')[1].say('click', { target: { closest: () => null } });
assert.deepEqual([selected, held], ['o/a', true]);
assert.match(ids.held.textContent, /held while you read a\b/);
const next = all(repoOf('a', queued), repoOf('app', { platform }), repoOf('b', trainOf('ci')));
next.repos[0].train = trainOf('ci').train; // both have a train now, and b was never seen
show(next.repos);
assert.equal(order(), 'appa|b');
assert.equal(onMap('loco').length, 1); // b has no line yet
root.say('pointerover', { target: carOn(302)[0] });
page.say('keydown', { key: 'Escape' });
assert.deepEqual([tipWords(), held, order()], [null, true, 'appa|b']);
page.say('keydown', { key: 'Escape' });
assert.deepEqual([held, order(), ids.held.textContent], [false, 'abapp|', '']);
assert.equal(onMap('loco').length, 2);
page.say('keydown', { key: 'Escape' }); // nothing to let go of
assert.equal(held, false);
// A held repo that goes away holds nothing.
tab('b').say('click');
assert.equal(held, true);
show(all(repoOf('a', queued)).repos);
assert.deepEqual([selected, held], ['o/a', false]);
JS
}

@test "map page: the first events sort the lines once more, also while a line is held (#71)" {
  several <<'JS'
const first = { end: 5, events: [written(600, { kind: 'claimed', repo: 'O/B', ref: null, text: '' })], reset: false };
await reply('/snapshot.json', all(repoOf('a', queued), repoOf('b', queued)));
assert.equal(order(), 'ab|');
tab('a').say('click');
await reply('/events.json', first);
assert.equal(order(), 'ab|');
tab('a').say('click');
assert.equal(order(), 'ba|');
// Later events inside a group move nothing, and a log that starts again forgets the times.
takeEvents([written(0, { kind: 'claimed', repo: 'o/a', ref: null, text: '' })], { first: false, reset: false });
assert.equal(order(), 'ba|');
takeEvents([], { first: false, reset: true });
assert.equal(newest.size, 0);
JS
}

@test "map page: a shipped train reaches the terminus before its line goes or moves (#71)" {
  several <<'JS'
motion.matches = false;
const out = (...more) => all(repoOf('a', Object.assign({}, ...more)), repoOf('b', queued));
await reply('/snapshot.json', out(trainOf('verify')));
draws(0);
assert.equal(order(), 'ab|');
show(out(past('shipped')).repos);
assert.deepEqual([order(), onMap('loco').length], ['ab|', 1]);
draws(10);
draws(700);
draw();
assert.deepEqual([order(), onMap('loco').length], ['ab|', 1]);
draws(10);
draws(2000);
assert.deepEqual([order(), onMap('loco').length, trains.size], ['b|a', 0, 0]);

// The data turns stale on the way: the train can't slide, so the line doesn't wait for it.
show(out(trainOf('verify', { id: '20261212-1' })).repos);
assert.equal(order(), 'ab|');
draws(0);
show(out(past('shipped')).repos);
draws(10);
draws(300);
assert.equal(order(), 'ab|');
last.snap.stale = true;
checkKnown();
assert.deepEqual([order(), onMap('loco').length, trains.size], ['b|a', 0, 0]);
JS
}

@test "map page: a train goes along when its line changes row, and only slides between stations (#71)" {
  several <<'JS'
motion.matches = false;
const f = (more) => all(...six(repoOf('f', more)));
await reply('/snapshot.json', all(...six(repoOf('f', queued))));
assert.equal(order(), 'abcdef|');
tab('f').say('click');
show(f(trainOf('ci')).repos);
const name = 'o/f 20261212-1';
const at = () => trains.get(name).at;
const station = (which) => lineOf('o/f').stations.find((x) => x.name === which).distance;
const near = (x, y) => assert(Math.abs(x - y) < 1e-6, `${x} ${y}`);
near(at(), station('CI'));
const before = at();
tab('f').say('click');
assert.equal(order(), 'fabcde|');
assert(Math.abs(at() - before) > 1);
near(at(), station('CI'));
assert.equal(at(), trains.get(name).goal);

// At rest at the terminus, then on another row, where the last digit can differ, and then shipped.
tab('f').say('click');
show(all(...[...'abcde'].map((n) => repoOf(n, trainOf('ci', { id: `t-${n}` }))), repoOf('f', trainOf('finish'))).repos);
draws(0);
draws(2000);
near(at(), station('Terminus'));
newest = new Map([...'abcde'].map((n) => [`o/${n}`, 9]));
ranked.groups.clear();
tab('f').say('click');
assert.equal(order(), 'abcdef|');
near(at(), station('Terminus'));
const train = trains.get(name);
train.at += 1e-9;
train.goal += 1e-9;
assert.notEqual(train.at, station('Terminus'));
show(all(...[...'abcde'].map((n) => repoOf(n, trainOf('ci', { id: `t-${n}` }))), repoOf('f', past('shipped'))).repos);
assert.equal(order(), 'abcde|f');
assert(!trains.has(name));
JS
}

@test "map page: a train at the platform keeps its words high when its line moved by a hair (#71)" {
  several <<'JS'
await reply('/snapshot.json', all(repoOf('a', trainOf('gate'))));
const train = trains.get('o/a 20261212-1');
const high = train.words[0].attrs.y;
train.at += 1e-9; // the last digit, after a move to another row
train.goal += 1e-9;
draw();
assert(Math.abs(train.words[0].attrs.y - high) < 1, `${high} ${train.words[0].attrs.y}`);
JS
}

@test "map page: cars board from the platform of the line where it is now (#71)" {
  several <<'JS'
motion.matches = false;
const platform = { checked_at: new Date(start - 60000).toISOString(), ready: [car(301), car(302)], parked: [] };
const more = { ...platform, ready: [car(401), car(402), car(403)] }; // the others have more ready cars
await reply('/snapshot.json', all(...six(repoOf('app', { platform })).map((r) => (r.repo === 'o/app' ? r : { ...r, platform: more }))));
assert.equal(order(), 'abcdeapp|');
const old = spots.get('o/app').get(302);
takeEvents([written(0, assembled)], { first: false, reset: false });
assert.equal(order(), 'appabcde|');
const spot = berths(lineOf('o/app'), platform.ready).get(302);
assert.notDeepEqual(spot, old);
const place = () => carOn(302)[0].attrs.transform;
assert(place().startsWith(`translate(${spot.x} ${spot.y})`), place());
// And again when the line moves on the way.
draws(10);
draws(300);
const train = trains.get('o/app 20261212-1');
const { part } = train.boarding;
newest = new Map([['o/a', time * 2]]);
show(repos.map((r) => (r.repo === 'o/a' ? { ...r, ...trainOf('ci', { id: 't-a' }) } : r)));
assert.equal(order().slice(0, 4), 'aapp');
assert.equal(train.boarding.part, part);
assert.deepEqual(train.boarding.from[1], berths(lineOf('o/app'), platform.ready).get(302));
JS
}

@test "map page: a bump arc follows its line, and goes when the line does (#71)" {
  several <<'JS'
const bump = written(0, { kind: 'bumped', repo: 'o/b', ref: 'o/b#5', text: '#5 bumped: tests failed' });
await reply('/snapshot.json', all(repoOf('a', work(2)), repoOf('b', work(1))));
await reply('/events.json', { end: 5, events: [], reset: false });
assert.equal(order(), 'ab|');
takeEvents([bump], { first: false, reset: false });
const { el, path } = arcs.get('o/b');
const fits = () => path.attrs.d.startsWith(`M${lineOf('o/b').stations[1].x} ${lineOf('o/b').y - 10}Q`);
assert(fits());
const before = path.attrs.d;
show(all(repoOf('a', work(2)), repoOf('b', trainOf('ci'))).repos);
assert.equal(order(), 'ba|');
assert.equal(onMap('bump')[0], el);
assert.notEqual(path.attrs.d, before);
assert(fits());
show(all(repoOf('a', work(2)), repoOf('b')).repos);
assert.deepEqual([order(), onMap('bump').length, arcs.size], ['a|b', 0, 0]);
// A quiet repo has no line to draw one on.
takeEvents([bump], { first: false, reset: false });
assert.equal(onMap('bump').length, 0);
JS
}

@test "map page: the card folds a parked car's other reasons, and the cars after the fifth (#71)" {
  several <<'JS'
const parked = Array.from({ length: 6 }, (x, i) => ({ ...car(341 + i), reasons: ['draft'] }));
parked[0].reasons = ['draft', 'from a fork', 'marker WIP'];
parked[1].title = null;
const it = all(repoOf('app', { platform: { checked_at: null, ready: [], parked } }));
await reply('/snapshot.json', it);
const folds = () => ids.card.all((el) => el.tag === 'details');
assert.match(ids.card.textContent, /6 parked cars/);
assert.equal(folds().length, 2);
const [reasons, rest] = folds();
assert.equal(reasons.children[0].textContent, ' Car 341 · Still a draft +2 more');
assert.deepEqual(reasons.all((el) => el.tag === 'li').map((el) => el.textContent), ['Comes from a fork', 'Its text says WIP']);
assert.equal(rest.textContent, '1 more parked car#346 Car 346 · Still a draft');
assert.match(ids.card.textContent, /#342 Still a draft#343 Car 343/);
// What the reader opened stays open.
Object.assign(reasons, { isConnected: true, open: true });
reasons.say('toggle');
draw();
assert.deepEqual(folds().map((el) => el.attrs.open), ['', undefined]);
JS
}

@test "map page: under each label, whose site and whose train it is, also beside a repo named like the host (#157)" {
  several <<'JS'
const commit = '3ea3f82aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa';
const site = (address, more) => ({ host: new URL(address).host, version_url: address, commit, ...more });
const when = new Date(time - 60000).toISOString();
const ended = (status, more) => ({ id: '20261212-1', status, when, merge_only: false, cars: [], cause: null, ...more });
const list = [
  repoOf('o.github.io', { ...work(9), destination: site('https://o.github.io/version'), last_train: ended('shipped') }),
  repoOf('app', { ...work(8), destination: site('https://o.github.io/app/version'), last_train: ended('abandoned', { cause: 'review' }) }),
  repoOf('tool', { ...work(7), merge_only: true, last_train: ended('shipped', { merge_only: true }) }),
  repoOf('new', { ...work(6), last_train: ended('abandoned') }),
  repoOf('long', { ...work(5), destination: site(`https://o.github.io/${'a'.repeat(60)}/version`, { commit: null }) }),
];
await reply('/snapshot.json', { ...all(...list), machine: 'box.local' });
const at = clock(when, time);
const line = (name) => onMap('repo')[lined.findIndex((r) => r.repo === 'o/' + name)];
const under = (name) => line(name).all((el) => el.tag === 'text' && /^(Live|Last train|GitHub only)/.test(el.textContent))
  .map((el) => [el.textContent, Number(el.attrs.y) - lineOf('o/' + name).y, el.attrs.class.split(' ').filter((c) => c && c !== 'end').join(' ')]);
assert.deepEqual(under('o.github.io'), [['Live: 3ea3f82 at o.github.io', 59, 'small'], [`Last train: shipped, ${at}.`, 71, 'small go']]);
assert.deepEqual(under('app'), [['Live: 3ea3f82 at o.github.io/app', 59, 'small'], [`Last train: sent back in review, ${at}. Nothing merged.`, 71, 'small muted']]);
assert.deepEqual(under('tool'), [['GitHub only', 59, 'small'], [`Last train: merged, ${at}.`, 71, 'small go']]);
assert.deepEqual(under('new'), [[`Last train: called off, ${at}. Nothing merged.`, 59, 'small muted']]);
assert.deepEqual(under('long'), [[`Live: unknown commit at o.github.io/${'a'.repeat(27)}…`, 59, 'small']]);
assert.equal(onMap('host').length, 0);
assert.equal(onMap('here').length, 1);
assert(root.all((el) => el.tag === 'text' && el.textContent === 'box').length > 0);
assert.doesNotMatch(root.textContent, /Mac/);

select('o/app');
assert.match(ids.card.textContent, /Live: 3ea3f82 at o\.github\.io\/appLast train: sent back in review, .*Nothing merged\./);
select('o/long');
assert(ids.card.textContent.includes(`o.github.io/${'a'.repeat(60)}`));
const row = ids.departures.children.find((el) => el.textContent.includes('sent back in review'));
assert(row.textContent.includes('app'));
assert(row.all((el) => el.tag === 'td' && el.attrs.class === 'muted').length === 1);
takeEvents([written(0, abandoned)], { first: false, reset: false });
assert.equal(ids.events.all((el) => el.attrs.class === 'muted' && /abandoned/.test(el.textContent)).length, 1);
JS
}

# ---- On a phone (#45) ----

@test "map page: on a phone each line has its own strip and runs down it, to the same scale (#45)" {
  page <<'JS'
const assert = require('node:assert');
const wide = layout(1).lines[0];
const along = (line) => line.stations.map((s) => Math.round((s.distance - line.stations[0].distance) * 100) / 100);
assert.deepEqual(layout(0, '', true).lines, []);
for (let n = 1; n <= 12; n++) {
  const map = layout(n, 'box.local', true);
  assert.deepEqual([map.upright, map.desk, map.lines.length, map.zones.length, map.notes.length], [true, null, n, 2 * n, n]);
  map.lines.forEach((line, i) => {
    for (const [x, y] of line.points) assert(x > 0 && x < map.width && y > line.top && y < line.top + 585);
    assert.equal(line.top, i * 585);
    assert.deepEqual(along(line), along(wide)); // a turned phone leaves the trains at their stations
    let before = -1;
    for (const s of line.stations) {
      assert.deepEqual(pointAt(line, s.distance), { x: s.x, y: s.y, angle: 90 });
      assert(s.y > before);
      before = s.y;
    }
    assert.equal(line.stations.at(-1).name, 'Terminus');
    const inside = (zone, s) => s.y > zone.y && s.y < zone.y + zone.h;
    const [github, here] = map.zones.slice(2 * i);
    assert.equal(here.name, 'box');
    assert.deepEqual(line.stations.map((s) => (inside(here, s) ? 'here' : inside(github, s) ? 'github' : 'production')),
      ['here', 'here', 'here', 'github', 'github', 'production', 'production', 'production']);
  });
  assert.equal(map.height, n * 585);
}
// Beside the line and behind the platform, in every direction.
const [right, left] = layout(2).lines;
const down = layout(1, '', true).lines[0];
const step = (line) => {
  const { x, y } = line.stations[1];
  return [...berths(line, [{ pr: 1 }, { pr: 2 }]).values()].map((p) => [Math.round(p.x - x), Math.round(p.y - y)]);
};
assert.deepEqual([step(right), step(left), step(down)], [[[0, -17], [-13, -17]], [[0, -17], [13, -17]], [[-17, 0], [-17, -13]]]);
JS
}

# What the tests of the upright map share. `boxes` has the place of each text, by a generous estimate.
PHONE="
narrow.matches = true;
const turn = (to) => { narrow.matches = to; turned.forEach((act) => act()); };
const boxes = () => root.all((el) => el.tag === 'text' && el.textContent !== '').map((el) => {
  const classes = (el.attrs.class || '').split(' ');
  const w = 6.6 * el.textContent.length;
  const x = Number(el.attrs.x) - (classes.includes('end') ? w : classes.includes('middle') ? w / 2 : 0);
  return { words: el.textContent, x, y: Number(el.attrs.y) - 11, w, h: 11 };
});
const clear = (what) => {
  const all = boxes();
  all.forEach((a, i) => {
    assert(a.x >= 0 && a.x + a.w <= plan.width && a.y >= 0 && a.y + a.h <= plan.height, what + ': outside: ' + a.words);
    for (const b of all.slice(i + 1)) {
      assert(a.x >= b.x + b.w || b.x >= a.x + a.w || a.y >= b.y + b.h - 0.01 || b.y >= a.y + a.h - 0.01, what + ': ' + a.words + ' over ' + b.words);
    }
  });
};
const loco = () => onMap('loco')[0].attrs.transform;
const atStation = (name) => { const s = lineOf('o/app').stations.find((x) => x.name === name); return 'translate(' + s.x + ' ' + s.y + ') rotate('; };
const gone = () => snap(null, { last_train: { id: '20261212-1', status: 'shipped', when: new Date(time).toISOString(), merge_only: false, cars: [301] } }).repos;
"
phone() { # the test's JavaScript on stdin
  {
    printf '%s' "$PHONE"
    cat
  } | browser
}

@test "map page: on a phone no words lie over others or leave the map, wherever the train is (#45)" {
  phone <<'JS'
const reason = { reasons: ['draft'] };
const full = {
  signal: 'stop', lanes: [1, 2, 3, 4, 5, 6, 7, 8].map((n) => ({ lane: null, ref: 'o/app#10' + n })),
  platform: { checked_at: null, ready: [2, 3, 4, 5, 6, 7, 8, 9].map((n) => car(300 + n)), parked: [1, 2, 3, 4, 5, 6].map((n) => car(320 + n, reason)) },
  destination: { host: 'o.github.io', version_url: `https://o.github.io/${'a'.repeat(60)}/version`, commit: null },
  last_train: { id: '20261211-9', status: 'abandoned', cause: 'base-moved', when: '2026-12-11T14:05:00Z', merge_only: false, cars: [] },
};
const hopper = { ...snap(null).repos[0].hopper, queued: 12, needs_you: 3 };
const name = 'o/' + 'long-name-'.repeat(5);
const draws1 = (phaseNow, more) => {
  const { repos: [repo] } = snap(phaseNow, { ...full, hopper, ...more });
  show([{ ...repo, repo: name }, { ...repo, repo: 'o/other', train: null }]);
};
await reply('/snapshot.json', snap(null));
const many = { train: (p) => ({ id: '20261214-18', phase: p, since: '2026-12-11T03:00:00Z', working: false, cars: Array.from({ length: 12 }, (_, i) => car(400 + i)), release_pr: 900 }) };
for (const p of ['assembled', 'review', 'ci', 'merge', 'deploy', 'verify', 'checks', 'finish', 'a-phase-that-this-page-does-not-know']) {
  draws1(p, { train: many.train(p) });
  select(name);
  clear(p);
  for (const el of onMap('loco')) assert.match(el.attrs.transform, /rotate\(90\)/);
}
draws1(null, { assembling: { id: '20261214-18', since: '2026-12-11T03:00:00Z', testing: [302] } });
clear('assembling');
assert(boxes().some((b) => b.words === 'assembling 20261214-18'));
drawBump(find(name), Array.from({ length: 9 }, (_, i) => 'o/app#' + (500 + i)));
clear('bumped');
// The card still has the whole sentence, and the cars on the left keep apart.
assert.match(ids.card.textContent, /Last train: called off, the default branch moved, Dec 11 14:05\. Nothing merged\./);
const rects = [...onMap('ready'), ...onMap('parked')].slice(0, 6).map((el) => Number(el.attrs.x));
assert(rects.every((x) => x + 10 < 113)); // where the track begins
const right = Math.max(...onMap('parked').map((el) => Number(el.attrs.x) + 10));
assert(right < Math.min(...onMap('ready').map((el) => Number(el.attrs.x))));
JS
}

@test "map page: turning the phone puts a sliding train at its station, and lets a shipped one go (#45)" {
  phone <<'JS'
motion.matches = false;
const event = (what) => takeEvents([written(0, what)], { first: false, reset: false });
assert.equal(turned.length, 1);
turn(false); // before the first snapshot
turn(true);
await reply('/snapshot.json', snap('ci'));
assert(loco().startsWith(atStation('CI')));
for (const [phaseNow, station, to] of [['merge', 'Merge', false], ['deploy', 'Deploy', true]]) {
  event(stop(phaseNow));
  draws(10);
  draws(700);
  assert(!loco().startsWith(atStation(station)));
  turn(to);
  assert.equal(plan.upright, to);
  assert(loco().startsWith(atStation(station)), loco());
  draws(10);
  assert(loco().startsWith(atStation(station)), loco());
}
// A shipped train on its way to the terminus goes, and its quiet line with it.
event(stop('finish'));
draws(10);
draws(700);
show(gone());
assert.equal(onMap('loco').length, 1);
turn(false);
assert.equal(onMap('loco').length, 0);
assert.equal(trains.size, 0);
assert.deepEqual(ranked.lines, []);
JS
}

@test "map page: a tap on a phone's line selects it and shows its card, and a wide map stays put (#45)" {
  phone <<'JS'
let shown = 0;
const app = snap('ci').repos[0];
await reply('/snapshot.json', { ...snap('ci'), repos: [app, { ...app, repo: 'o/two', train: null, hopper: { ...app.hopper, in_progress: 1 } }] });
ids.card.scrollIntoView = () => { shown += 1; };
const tap = (i) => onMap('repo')[i].say('click', { target: { closest: () => null } });
assert.equal(onMap('strip').length, 2);
tap(1);
assert.deepEqual([selected, shown], ['o/two', 1]);
onMap('repo')[0].say('click', { target: { closest: () => true } }); // a car's link
assert.deepEqual([selected, shown], ['o/two', 1]);
turn(false);
assert.equal(onMap('strip').length, 0);
tap(0);
assert.deepEqual([selected, shown], ['o/app', 1]);
JS
  # The page and its style sheet turn at the same width.
  run grep -c '(max-width: 699.98px)' "$REPO_ROOT/map/internal/page/map.js"
  assert_output 1
  run grep -c '^@media.*(max-width: 699.98px)' "$REPO_ROOT/map/internal/page/map.css"
  assert_output 2
}

@test "map page: on a wide touch screen a tap on a line's track selects that line, also beside the desk (#241)" {
  MAP_CSS="$REPO_ROOT/map/internal/page/map.css" browser <<'JS'
const css = require('node:fs').readFileSync(process.env.MAP_CSS, 'utf8');
const touch = css.slice(css.indexOf('@media (pointer: coarse) {'));
const widthIn = (text, rule) => {
  const found = new RegExp('^\\s*' + rule.replaceAll('.', '\\.') + ' \\{[^}]*stroke-width: (\\d+)', 'm').exec(text);
  assert(found, 'map.css has no width for ' + rule);
  return Number(found[1]);
};
const near = (el) => el.attrs.class.split(' ').includes('near');
const toSegment = ([x, y], [[ax, ay], [bx, by]]) => {
  const [dx, dy] = [bx - ax, by - ay];
  const t = Math.max(0, Math.min(1, ((x - ax) * dx + (y - ay) * dy) / (dx * dx + dy * dy)));
  return Math.hypot(x - ax - t * dx, y - ay - t * dy);
};
// The line that a tap here selects: the hit area drawn last is on top. Their ends and joins are round.
const areas = () => onMap('hit').map((el) => {
  const points = el.attrs.d.slice(1).split('L').map((p) => p.split(' ').map(Number));
  return { line: onMap('repo').indexOf(el.parent), reach: (near(el) ? widthIn(css, '.hit.near') : widthIn(touch, '.hit')) / 2,
    segments: points.slice(1).map((p, i) => [points[i], p]) };
});
const tapped = (all, p) => all.findLast((a) => a.segments.some((s) => toSegment(p, s) <= a.reach))?.line;

const busy = (n) => ({ ...snap('ci'), repos: Array.from({ length: n }, (_, i) => ({ ...snap('ci').repos[0], repo: 'o/app' + i })) });
for (let n = 1; n <= 12; n++) {
  show(busy(n).repos);
  assert.equal(onMap('repo').length, n);
  const all = areas();
  plan.lines.forEach((line, i) => {
    line.points.slice(1).forEach(([bx, by], k) => {
      const [ax, ay] = line.points[k];
      const long = Math.hypot(bx - ax, by - ay);
      const [ux, uy] = [(bx - ax) / long, (by - ay) / long];
      for (let d = 0; d <= long; d += 2) {
        for (const side of [-5, 0, 5]) { // the drawn track is at most 11 wide
          const p = [ax + d * ux - side * uy, ay + d * uy + side * ux];
          assert.equal(tapped(all, p), i, `${n} lines: a tap on line ${i + 1} at ${p}`);
        }
      }
    });
    // A finger's 44px at the stations, in a window of 700px.
    for (const s of line.stations) for (const up of [-41, 41]) assert.equal(tapped(all, [s.x, s.y + up]), i, `${n} lines: beside ${s.name} of line ${i + 1}`);
  });
}
// An upright line has one area, all the way down.
narrow.matches = true;
show(busy(12).repos);
assert.deepEqual([onMap('hit').length, onMap('near').length], [12, 0]);
JS
}
