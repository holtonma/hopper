// Where everything on the map goes, and what it says. Only pure functions: no page, no clock.
// test/unit/map_page.bats runs this file in Node.
'use strict';

const WIDTH = 1200;
const ROW = 140; // between the lines of one corner
const DESK = { w: 200, h: 72 };
const BEND = 40;
const FIRST = 140; // from the centre to the Hopper station; the Terminus is at LAST
const LAST = 575;
// A snapshot older than this turns the light amber: a minute between polls, then an answer that can
// take FETCH_LIMIT_MS (map.js) at most.
const OLD_SECONDS = 200;
const RECENT_MS = 90000; // older events, read after a pause, move nothing on the map

const STATIONS = [
  { name: 'Hopper', at: 0 }, { name: 'Platform', at: 0.26 }, { name: 'Review', at: 0.4 }, { name: 'CI', at: 0.51 },
  { name: 'Merge', at: 0.62 }, { name: 'Deploy', at: 0.74 }, { name: 'Verify', at: 0.86 }, { name: 'Terminus', at: 1 },
];
const offset = (at) => FIRST + at * (LAST - FIRST);

const PHASES = {
  assembled: 'Platform', gate: 'Platform', review: 'Review', ci: 'CI', merge: 'Merge',
  deploy: 'Deploy', verify: 'Verify', checks: 'Verify', revert: 'Verify', finish: 'Terminus',
};

// The station a train is at. A phase this page doesn't know is shown by its own name.
function stationOf(phase) {
  const known = Object.hasOwn(PHASES, phase);
  return { station: known ? PHASES[phase] : 'Platform', words: known && !['revert', 'checks'].includes(phase) ? PHASES[phase] : phase };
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

function todoWords(todo) {
  const held = todo.held || {};
  const say = (n, one, many) => (n > 0 ? [`${n} ${n === 1 ? one : many}`] : []);
  return [
    `${todo.takeable} ready for a lane`,
    ...say(held['needs-owner'], 'needs your answer', 'need your answer'),
    ...say(held['owner-task'], 'is your task', 'are your tasks'),
    ...say(held['store-release'], 'waits for the store release', 'wait for the store release'),
    ...say(held.wontfix, "won't be done", "won't be done"),
  ].join('; ');
}

// #12 for an item of this repo, else the whole ref.
function shortRef(ref, repo) {
  const [owner, number] = ref.split('#');
  return sameRepo(owner, repo) ? `#${number}` : ref;
}

// What a held item waits for: other items, never the owner.
const waitingWords = (item, repo) => `Waiting for ${item.for.map((ref) => shortRef(ref, repo)).join(', ')}`;

// 14:05 today, Dec 11 14:05 on another day, and nothing for a time that can't be read.
function clock(time, now) {
  const t = new Date(time);
  if (time === null || Number.isNaN(t.getTime())) return '';
  const two = (n) => String(n).padStart(2, '0');
  const day = t.toDateString() === new Date(now).toDateString() ? '' : `${t.toLocaleDateString('en', { month: 'short', day: 'numeric' })} `;
  return `${day}${two(t.getHours())}:${two(t.getMinutes())}`;
}

// The last train's end: only a shipped one is called shipped, and merged when nothing was deployed.
function lastTrainWords(last, now) {
  const known = { shipped: ['last shipped', 'go'], reverted: ['reverted', 'stop'], abandoned: ['abandoned', 'wait'], 'revert-failed': ['revert failed', 'stop'] };
  const [words, tone] = Object.hasOwn(known, last.status) ? known[last.status] : [String(last.status), 'wait'];
  const said = last.status === 'shipped' && last.merge_only ? 'last merged' : words;
  return { text: `${said} ${clock(last.when, now)}`.trim(), tone };
}

// Frequent kinds, never pushed to the owner. The map itself shows what they say.
const QUIET = ['stop', 'ready', 'claimed', 'queued', 'started', 'in-review'];
const shownEvents = (events) => events.filter((e) => !QUIET.includes(e.kind));

// Events name a repo in lower case, the snapshot as the board does.
const sameRepo = (a, b) => String(a).toLowerCase() === String(b).toLowerCase();

const isRecent = (event, now) => now - Date.parse(event.time) <= RECENT_MS; // false without a time

// The repos after an event of a train: the map moves before the next snapshot comes. An event that
// doesn't fit the train on the line changes nothing, and gives the same array back.
// lib/hopper/cmd_depart.sh writes these events.
function applyEvent(repos, event) {
  const id = event.train;
  const at = repos.findIndex((r) => sameRepo(r.repo, event.repo));
  if (at < 0 || !id) return repos;
  const { train, last_train: past } = repos[at];
  const text = String(event.text);
  let next;
  if (event.kind === 'assembled') { // "train 20261212-7: o/app#12, o/app#14"
    const cars = [...text.matchAll(/#(\d+)/g)].map(([, n]) => Number(n));
    const release = /#(\d+)$/.exec(event.ref);
    if (train || cars.length === 0 || !release || (past && past.id === id)) return repos;
    next = { id, phase: 'assembled', cars, release_pr: Number(release[1]) };
  } else {
    if (!train || train.id !== id) return repos;
    const stop = /^train \S+ at (\S+)$/.exec(text);
    const phases = { stop: stop && stop[1], merging: 'merge', shipped: 'finish' };
    const phase = Object.hasOwn(phases, event.kind) ? phases[event.kind] : null;
    if (event.kind === 'abandoned') next = null;
    else if (phase && phase !== train.phase) next = { ...train, phase };
    else return repos;
  }
  return repos.with(at, { ...repos[at], train: next });
}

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

function ago(seconds) {
  const s = Math.max(0, Math.round(seconds));
  return s < 120 ? `${s} s ago` : `${Math.round(s / 60)} min ago`;
}

// How old the data is, and why it can't be trusted, if so: then the light is amber. `last` is
// {snap, at}, or null before the first snapshot; `stream` is {live, down}; times are in milliseconds.
function freshness({ last, opened, problem, stream }, now) {
  const down = stream.down ? 'The live stream is down, so the map is updated once a minute.' : '';
  const late = `No new snapshot for more than ${OLD_SECONDS} seconds.`;
  if (!last) return { text: 'Loading…', why: problem || down || (now - opened > OLD_SECONDS * 1000 ? late : '') };
  const { snap, at } = last;
  const age = snap.age_seconds + (now - at) / 1000;
  const read = snap.board ? Date.parse(snap.board.read_at) : NaN;
  const text = `${stream.live ? 'Live. ' : ''}Updated ${ago(age)}${Number.isNaN(read) ? '' : `, board read ${ago((now - read) / 1000)}`}`;
  const failed = snap.error || (snap.stale ? 'The last refresh failed.' : '') || (snap.board && snap.board.error);
  return { text, why: problem || down || failed || (age > OLD_SECONDS ? late : '') };
}
