// Where everything on the map goes, and what it says. Only pure functions: no page, no clock.
// test/unit/map_page.bats runs this file in Node.
'use strict';

const WIDTH = 1200;
const ROW = 140; // between the lines of one corner
const DESK = { w: 200, h: 72 };
const BEND = 40;
const FIRST = 140; // from the centre to the Hopper station; the Terminus is at LAST
const LAST = 575;
const COLOURS = 6; // .line0 to .line5 in map.css
const OLD_SECONDS = 30; // a snapshot older than this turns the light amber

const STATIONS = [
  { name: 'Hopper', at: 0 }, { name: 'Platform', at: 0.26 }, { name: 'Review', at: 0.4 }, { name: 'CI', at: 0.51 },
  { name: 'Merge', at: 0.62 }, { name: 'Deploy', at: 0.74 }, { name: 'Verify', at: 0.86 }, { name: 'Terminus', at: 1 },
];
const offset = (at) => FIRST + at * (LAST - FIRST);

const PHASES = {
  assembled: 'Platform', gate: 'Platform', review: 'Review', ci: 'CI', merge: 'Merge',
  deploy: 'Deploy', verify: 'Verify', revert: 'Verify', finish: 'Terminus',
};

// The station a train is at. A phase this page doesn't know is shown by its own name.
function stationOf(phase) {
  const known = Object.hasOwn(PHASES, phase);
  return { station: known ? PHASES[phase] : 'Platform', words: known && phase !== 'revert' ? PHASES[phase] : phase };
}

// One line per repo, dealt over the four corners. In a corner, the line nearest the desk leaves
// it furthest from the centre, so the lines never cross.
function layout(count) {
  const rows = Math.max(1, Math.ceil(count / 4));
  const height = 2 * (ROW * rows + 125);
  const cx = WIDTH / 2;
  const cy = height / 2;
  const lines = [];
  for (let i = 0; i < count; i++) {
    const row = Math.floor(i / 4);
    const right = i % 2 === 0 ? 1 : -1;
    const down = i % 4 < 2 ? -1 : 1;
    const out = 24 + 26 * (rows - 1 - row);
    const level = ROW * (row + 1);
    const points = [[out, DESK.h / 2], [out, level - BEND], [out + BEND, level], [LAST, level]]
      .map(([x, y]) => [cx + right * x, cy + down * y]);
    const run = lengthOf(points.slice(0, 3)) - (out + BEND);
    const stations = STATIONS.map(({ name, at }) => ({ name, x: cx + right * offset(at), distance: run + offset(at) }));
    lines.push({ points, stations, right, y: cy + down * level });
  }
  // A zone ends halfway between two stations, at the same x for every line.
  const zone = (name, a, b, inset) => {
    const half = (offset(STATIONS[a].at) + offset(STATIONS[b].at)) / 2;
    return { name, x: cx - half, y: inset, w: 2 * half, h: height - 2 * inset };
  };
  return {
    width: WIDTH, height, lines, desk: { x: cx - DESK.w / 2, y: cy - DESK.h / 2, ...DESK },
    zones: [zone('GitHub', 4, 5, 8), zone('On your Mac', 2, 3, 36)],
  };
}

function lengthOf(points) {
  let sum = 0;
  for (let i = 1; i < points.length; i++) sum += Math.hypot(points[i][0] - points[i - 1][0], points[i][1] - points[i - 1][1]);
  return sum;
}

// The place on a line this far from the desk, and its direction in degrees.
function pointAt(line, distance) {
  let left = Math.max(0, distance);
  for (let i = 1; ; i++) {
    const [[x1, y1], [x2, y2]] = [line.points[i - 1], line.points[i]];
    const long = Math.hypot(x2 - x1, y2 - y1);
    if (left <= long || i === line.points.length - 1) {
      const t = Math.min(1, left / long);
      return { x: x1 + t * (x2 - x1), y: y1 + t * (y2 - y1), angle: (Math.atan2(y2 - y1, x2 - x1) * 180) / Math.PI };
    }
    left -= long;
  }
}

// What the Todo items wait for, a line each. Items with the status Needs you aren't among them.
function todoWords(todo) {
  const held = todo.held || {};
  const say = (n, one, many) => (n > 0 ? [`${n} ${n === 1 ? one : many}`] : []);
  return [
    `${todo.takeable} ready for a lane`,
    ...say(held['needs-owner'], 'waiting for your answer', 'waiting for your answer'),
    ...say(held['owner-task'], 'your own task', 'your own tasks'),
    ...say(held['store-release'], 'waiting for the store release', 'waiting for the store release'),
    ...say(held.wontfix, "won't be done", "won't be done"),
  ];
}

// A check's results in plain words, the ones that matter most first.
const CI_WORDS = [
  ['failure', 'CI failed'], ['error', 'CI failed'], ['startup_failure', 'CI failed'], ['timed_out', 'CI timed out'],
  ['cancelled', 'CI was cancelled'], ['action_required', 'CI needs your action'], ['pending', 'CI is still running'],
  ['expected', 'CI is still running'], ['stale', 'CI is out of date'], ['skipped', 'CI was skipped'], ['neutral', 'CI gave no result'],
];
const REASONS = [
  [/^CI: (.+) has not run$/, (name) => `CI hasn't run: ${name}`],
  // Several checks of one name have their results joined: "is failure/success".
  [/^CI: (.+) is ([a-z_/]+)$/, ciWords],
  [/^CI: (.+) ([a-z_]+)$/, ciWords],
  [/^hopper item is (.+), not In review$/, (status) => `Its item is ${status}, not In review`],
  [/^touches (.+)$/, (path) => `Touches ${path}, which trains never carry`],
  [/^label (.+)$/, (name) => `Has the label ${name}`],
  [/^marker (.+)$/, (words) => `Its text says ${words}`],
  [/^review: (.+)$/, (why) => `Review: ${why}`],
  [/^closes several hopper issues$/, () => 'Closes several hopper issues'],
  [/^draft$/, () => 'Still a draft'],
  [/^from a fork$/, () => 'Comes from a fork'],
  [/^conflicts with the default branch$/, () => 'Conflicts with the default branch'],
  [/^Dependabot major version bump/, () => "A major Dependabot bump, or a title hopper can't read"],
];

function ciWords(name, results) {
  const found = CI_WORDS.find(([result]) => results.split('/').includes(result));
  return found ? `${found[1]}: ${name}` : null;
}

// Why train check parked a car (the reasons train_gate in lib/hopper/cmd_train.sh writes), in
// plain words. A reason this page doesn't know is shown as it is.
function plainReason(reason) {
  for (const [pattern, words] of REASONS) {
    const match = pattern.exec(reason);
    const said = match && words(...match.slice(1));
    if (said) return said;
  }
  return reason;
}
const plainReasons = (reasons) => [...new Set(reasons.map(plainReason))];

// 14:05 today, Dec 11 14:05 on another day, and nothing for a time that can't be read.
function clock(time, now) {
  const t = new Date(time);
  if (time === null || Number.isNaN(t.getTime())) return '';
  const two = (n) => String(n).padStart(2, '0');
  const day = t.toDateString() === new Date(now).toDateString() ? '' : `${t.toLocaleDateString('en', { month: 'short', day: 'numeric' })} `;
  return `${day}${two(t.getHours())}:${two(t.getMinutes())}`;
}

// The last train's end: only a shipped one is called shipped.
function lastTrainWords(last, now) {
  const known = { shipped: ['last shipped', 'go'], reverted: ['reverted', 'stop'], abandoned: ['abandoned', 'wait'], 'revert-failed': ['revert failed', 'stop'] };
  const [words, tone] = Object.hasOwn(known, last.status) ? known[last.status] : [String(last.status), 'wait'];
  return { text: `${words} ${clock(last.when, now)}`.trim(), tone };
}

// Frequent kinds, never pushed to the owner. The map itself shows what they say.
const QUIET = ['stop', 'ready', 'claimed', 'queued', 'started', 'in-review'];
const shownEvents = (events) => events.filter((e) => !QUIET.includes(e.kind));

// Events name a repo in lower case, the snapshot as the board does.
const sameRepo = (a, b) => String(a).toLowerCase() === String(b).toLowerCase();

// The first line of an event's text, at most 200 characters: a bump can carry a whole test log.
function brief(text) {
  const line = String(text || '').trim().split(/[\r\n]/)[0];
  return line.length > 200 ? `${line.slice(0, 199)}…` : line;
}

// The cars at the platform. The list is from the last train check, so until the next one it can
// still hold the open train's cars, or those of a train that shipped after it. `seen` holds the
// cars of the trains this page saw, by train id.
function waitingCars({ platform, train, last_train: past }, seen) {
  const gone = new Set(train ? train.cars : []);
  if (past && past.status === 'shipped' && seen.has(past.id) && Date.parse(platform.checked_at) < Date.parse(past.when)) {
    for (const pr of seen.get(past.id)) gone.add(pr);
  }
  return platform.ready.filter((car) => !gone.has(car.pr));
}

// ---- Which repos come first. docs/map.md describes the rule. ----

// How active a repo is. Group 1 has a train out, 2 has work moving, 3 has something queued or
// waiting for the owner, 4 is quiet. `ready` is how many cars wait at its platform: their items
// are In review, so they aren't counted twice. Stopped departures don't matter here.
function activityOf({ repo, train, hopper, platform, last_train: past }, ready) {
  const moving = hopper.in_progress + Math.max(hopper.in_review, ready);
  const held = hopper.todo.held || {};
  const waits = hopper.queued > 0 || hopper.needs_you > 0 || held['needs-owner'] > 0 || held['owner-task'] > 0
    || platform.parked.length > 0 || (past !== null && past.status === 'revert-failed');
  return { repo, moving, group: train ? 1 : moving > 0 ? 2 : waits ? 3 : 4 };
}

// The busiest first: by group, in group 2 by how much is moving, then the newest event, then the
// name. `newest` has the time of each repo's newest event, by its name in lower case.
function rank(activities, newest) {
  const name = ({ repo }) => repo.toLowerCase();
  const time = (a) => newest.get(name(a)) || 0;
  return [...activities].sort((a, b) => a.group - b.group || (a.group === 2 ? b.moving - a.moving : 0)
    || time(b) - time(a) || (name(a) < name(b) ? -1 : 1));
}

// `before` with these events' times added. Every kind counts, also those the list leaves out.
function newestEvents(before, events) {
  const newest = new Map(before);
  for (const { repo, time } of events) {
    const at = Date.parse(time);
    if (!repo || Number.isNaN(at)) continue;
    const key = String(repo).toLowerCase();
    newest.set(key, Math.max(at, newest.get(key) || 0));
  }
  return newest;
}

// The repos with a line and the quiet ones, in order, and the lines' colours. `groups` has each
// repo's group at the last sort: only when one differs now is a new sort due, so the page doesn't
// jump around. While the reader holds a line nothing moves, and the sort stays due.
function arrange(before, activities, newest, held) {
  const names = activities.map((a) => a.repo);
  const due = !before || activities.some((a) => a.group !== before.groups.get(a.repo));
  let lines;
  let quiet;
  let groups;
  if (due && !(before && held)) {
    const order = rank(activities, newest);
    lines = order.filter((a) => a.group < 4).map((a) => a.repo);
    quiet = order.filter((a) => a.group === 4).map((a) => a.repo);
    groups = new Map(activities.map((a) => [a.repo, a.group]));
  } else {
    lines = before.lines.filter((n) => names.includes(n));
    quiet = before.quiet.filter((n) => names.includes(n));
    quiet.push(...names.filter((n) => !lines.includes(n) && !quiet.includes(n))); // new ones, where they move no line
    groups = new Map([...before.groups].filter(([n]) => names.includes(n)));
  }
  return { lines, quiet, groups, colours: giveColours(lines, before ? before.colours : new Map()) };
}

// A colour number for each line; quiet repos have none. The first lines all differ, and a line
// keeps the colour it had when it can.
function giveColours(lines, before) {
  const given = new Map();
  const free = new Set(Array.from({ length: COLOURS }, (_, i) => i));
  const top = lines.slice(0, COLOURS);
  for (const name of top) if (free.delete(before.get(name))) given.set(name, before.get(name));
  for (const name of top.filter((n) => !given.has(n))) {
    const [next] = free;
    free.delete(next);
    given.set(name, next);
  }
  lines.slice(COLOURS).forEach((name, i) => given.set(name, before.has(name) ? before.get(name) : i % COLOURS));
  return given;
}

// A click on a line or its button: it holds the order, or lets go when it already did.
function clicked({ selected, held }, name) {
  return { selected: name, held: !(held && selected === name) };
}

function ago(seconds) {
  const s = Math.max(0, Math.round(seconds));
  return s < 120 ? `${s} s ago` : `${Math.round(s / 60)} min ago`;
}

// How old the data is, and why it can't be trusted, if so: then the light is amber. `last` is
// {snap, at}, or null before the first snapshot; times are in milliseconds.
function freshness({ last, opened, problem }, now) {
  const late = `No new snapshot for more than ${OLD_SECONDS} seconds.`;
  if (!last) return { text: 'Loading…', why: problem || (now - opened > OLD_SECONDS * 1000 ? late : '') };
  const { snap, at } = last;
  const age = snap.age_seconds + (now - at) / 1000;
  const read = snap.board ? Date.parse(snap.board.read_at) : NaN;
  const text = `Updated ${ago(age)}${Number.isNaN(read) ? '' : `, board read ${ago((now - read) / 1000)}`}`;
  const failed = snap.error || (snap.stale ? 'The last refresh failed.' : '') || (snap.board && snap.board.error);
  return { text, why: problem || failed || (age > OLD_SECONDS ? late : '') };
}
