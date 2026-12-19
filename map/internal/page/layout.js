// Where everything on the map goes, and what it says. Only pure functions: no page, no clock.
// test/unit/map_page.bats runs this file in Node.
'use strict';

const FORMAT = 2; // of hopper map --json; docs/map.md describes it
const WIDTH = 1200;
const ROW = 140; // between the lines of one corner
const DESK = { w: 200, h: 72 };
const BEND = 40;
const FIRST = 140; // from the centre to the Hopper station; the Terminus is at LAST
const LAST = 575;
// On a phone each line has a strip of its own, one below the other, and runs down it. Its track is as
// long as on the wide map, so a train is equally far along it when the phone is turned.
const STRIP = { w: 360, h: 585, x: 120, top: 70 }; // x and top: where the Hopper station is in it
const BESIDE = 30; // from an upright track to the words on its right
const BESIDE_CHARS = 30; // that fit there, and under the Terminus
const UNDER_CHARS = 51;
const COLOURS = 6; // .line0 to .line5 in map.css
// A snapshot older than this turns the light amber: a minute between polls, then an answer that can
// take FETCH_LIMIT_MS (dom.js) at most.
const OLD_SECONDS = 200;
const READY_DRAWN = 6;
const TIP_EDGE = 8; // between the tooltip and the window's edge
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
// it furthest from the centre, so the lines never cross. On a phone they are upright. `along` points
// away from the desk and `aside` to where ready cars wait; `siding` is how far aside parked cars are.
function layout(count, machine, upright = false) {
  if (upright) return uprightLayout(count, machine);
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
    const stations = STATIONS.map(({ name, at }) => ({ name, x: cx + right * offset(at), y: cy + down * level, distance: run + offset(at) }));
    lines.push({ points, stations, right, y: cy + down * level, along: [right, 0], aside: [0, -1], siding: -36 });
  }
  // A zone ends halfway between two stations, at the same x for every line.
  const zone = (kind, name, a, b, inset) => {
    const half = (offset(STATIONS[a].at) + offset(STATIONS[b].at)) / 2;
    const labels = [{ x: cx - half + 60, y: inset + 19, end: false }, { x: cx + half - 60, y: inset + 19, end: true }];
    return { kind, name, x: cx - half, y: inset, w: 2 * half, h: height - 2 * inset, rx: 90, labels };
  };
  return {
    upright: false, width: WIDTH, height, lines, notes: [{ x: 10, y: 24, end: false }, { x: WIDTH - 10, y: 24, end: true }], desk: { x: cx - DESK.w / 2, y: cy - DESK.h / 2, ...DESK },
    zones: [zone('github', 'GitHub', 4, 5, 8), zone('here', machineName(machine), 2, 3, 36)],
  };
}

function uprightLayout(count, machine) {
  const long = LAST - FIRST;
  const lines = [];
  const zones = [];
  const notes = [];
  for (let i = 0; i < count; i++) {
    const top = i * STRIP.h;
    const y = top + STRIP.top;
    const stations = STATIONS.map(({ name, at }) => ({ name, x: STRIP.x, y: y + at * long, distance: at * long }));
    lines.push({ points: [[STRIP.x, y], [STRIP.x, y + long]], stations, right: 1, y, top, along: [0, 1], aside: [-1, 0], siding: 36 });
    const zone = (kind, name, a, b, inset, from) => {
      const end = (stations[a].y + stations[b].y) / 2;
      return { kind, name, x: inset, y: top + from, w: STRIP.w - 2 * inset, h: end - top - from, rx: 18, labels: [{ x: STRIP.w - 20, y: top + from + 14, end: true }] };
    };
    const github = zone('github', 'GitHub', 4, 5, 4, 4);
    zones.push(github, zone('here', machineName(machine), 2, 3, 12, 23));
    notes.push({ x: STRIP.w - 20, y: github.y + github.h + 14, end: true });
  }
  return { upright: true, width: STRIP.w, height: Math.max(1, count * STRIP.h), lines, zones, notes, desk: null };
}

// The place `a` along a line and `b` aside from this one.
const spotOn = ({ along, aside }, p, a, b) => ({ x: p.x + a * along[0] + b * aside[0], y: p.y + a * along[1] + b * aside[1] });

// The machine the map runs on, without its domain. The browser may be on another one.
const machineName = (name) => cut(String(name || '').split('.')[0].trim(), 24) || 'This machine';

const cut = (text, most) => (text.length > most ? `${text.slice(0, most - 1)}…` : text);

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

// The track a train is working its way along: from the station before its own to its own.
function stretch(line, phase) {
  const at = line.stations.findIndex((s) => s.name === stationOf(phase).station);
  return { from: line.stations[at - 1], to: line.stations[at] };
}

// Where ready cars stand, by PR: beside the line, the first at the platform. Those that aren't
// drawn one by one share the last place.
function berths(line, cars) {
  return new Map(cars.map((car, i) => [car.pr, spotOn(line, line.stations[1], -13 * Math.min(i, READY_DRAWN - 1), 17)]));
}

// The tooltip's corner: centred above its car and touching it, or below when there is no room,
// and always inside the window.
function tipPlace(anchor, size, view) {
  const inside = (at, most) => Math.max(TIP_EDGE, Math.min(at, most - TIP_EDGE));
  const above = anchor.top - size.height;
  return {
    left: inside((anchor.left + anchor.right - size.width) / 2, view.width - size.width),
    top: above >= TIP_EDGE ? above : inside(anchor.bottom, view.height - size.height),
  };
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
  [/^CI: (.+?) has not run(?: \(a workflow left out .+\))?$/, (name) => `CI hasn't run: ${name}`],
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

// #12 for an item of this repo, else the whole ref.
function shortRef(ref, repo) {
  const [owner, number] = ref.split('#');
  return sameRepo(owner, repo) ? `#${number}` : ref;
}

// What a held item waits for: other items, never the owner.
const waitingWords = (item, repo) => `Waiting for ${item.for.map((ref) => shortRef(ref, repo)).join(', ')}`;

// How long ago that was; nothing for a time that can't be read.
function minutes(since, now) {
  const all = Math.floor((now - Date.parse(since)) / 60000);
  if (since === null || Number.isNaN(all)) return '';
  if (all < 1) return 'under 1 min';
  return all < 60 ? `${all} min` : `${Math.floor(all / 60)} h ${all % 60} min`;
}

// The station and the time there: "CI · 6 min". `known` is livenessKnown's answer: without it,
// nobody knows whether the train waits.
function trainWords(train, now, known) {
  const place = [stationOf(train.phase).words, minutes(train.since, now)].filter(Boolean).join(' · ');
  return known && !train.working ? `${place}, waiting` : place;
}

const assemblingWords = ({ id, since }, now) => [`assembling ${id}`, minutes(since, now)].filter(Boolean).join(' · ');

// Why a car of the open train wouldn't be ready any more, by the last check; else nothing.
function changedWords(platform, car) {
  const parked = platform.parked.find(({ pr }) => pr === car.pr);
  return parked ? `no longer ready: ${plainReasons(parked.reasons).join('; ')}` : '';
}

// That a ready car's tests run now, with the train it is tried on; else nothing.
const testedWords = ({ assembling }, car, known) => (known && assembling && assembling.testing.includes(car.pr) ? `being tested for train ${assembling.id}` : '');

// What a car is and how it is doing, for its tooltip and its name for screen readers.
function carWords(line, car, known) {
  const { repo, train, platform } = line;
  const issue = car.item && !sameRepo(car.item, `${repo}#${car.pr}`) ? ` for issue ${shortRef(car.item, repo)}` : '';
  let state = `ready, ${testedWords(line, car, known) || 'waiting for the next train'}`;
  if (train && train.cars.some(({ pr }) => pr === car.pr)) {
    const { words } = stationOf(train.phase);
    const place = words === train.phase ? `on train ${train.id}: ${words}` : `on train ${train.id}, at ${words}`;
    const why = changedWords(platform, car);
    state = `${place}${known && !train.working ? ', waiting' : ''}${why && ` · ${why}`}`;
  } else if (car.reasons) {
    state = `parked: ${plainReasons(car.reasons).join('; ')}`;
  }
  return { title: car.title, detail: `PR #${car.pr}${issue} · ${state}` };
}

// 14:05 today, Dec 11 14:05 on another day, and nothing for a time that can't be read.
function clock(time, now) {
  const t = new Date(time);
  if (time === null || Number.isNaN(t.getTime())) return '';
  const two = (n) => String(n).padStart(2, '0');
  const day = t.toDateString() === new Date(now).toDateString() ? '' : `${t.toLocaleDateString('en', { month: 'short', day: 'numeric' })} `;
  return `${day}${two(t.getHours())}:${two(t.getMinutes())}`;
}

// The live site, from the address of its version page: its host and folder, since a GitHub Pages host
// is also the name of another repo. hopper found no host when `host` is null; URL() would make one up.
function siteOf({ host, version_url: address }) {
  if (!host || !URL.canParse(address)) return 'live site';
  const url = new URL(address);
  return url.host + url.pathname.replace(/\/+$/, '').replace(/\/[^/]*$/, '');
}

const liveWords = (to, most = Infinity) => `Live: ${to.commit ? to.commit.slice(0, 7) : 'unknown commit'} at ${cut(siteOf(to), most)}`;

// How the last train ended: `said` in short, and `text` as a sentence. A train is called off only before
// its merge. That is grey: nothing is broken, and its cars go back to their lanes by themselves.
const ENDS = { shipped: ['shipped', 'go'], reverted: ['reverted', 'stop'], 'revert-failed': ['revert failed', 'stop', ' It needs you.'] };
const CAUSES = { review: 'sent back in review', ci: 'CI failed', 'car-changed': 'called off, a car changed', 'base-moved': 'called off, the default branch moved' };
function lastTrainWords(last, now) {
  let [said, tone, after = ''] = Object.hasOwn(ENDS, last.status) ? ENDS[last.status] : [String(last.status), 'muted'];
  if (last.status === 'shipped' && last.merge_only) said = 'merged';
  if (last.status === 'abandoned') {
    said = Object.hasOwn(CAUSES, last.cause) ? CAUSES[last.cause] : 'called off';
    after = ' Nothing merged.';
  }
  const time = clock(last.when, now);
  return { said, text: `Last train: ${said}${time && `, ${time}`}.${after}`, tone };
}

// Frequent kinds, never pushed to the owner. The map itself shows what they say.
// A duplicate that needs the owner comes with a parked event; one that is done needs nobody.
const QUIET = ['stop', 'ready', 'claimed', 'queued', 'started', 'in-review', 'busy', 'idle', 'duplicate'];
const shownEvents = (events) => events.filter((e) => !QUIET.includes(e.kind));

// Events name a repo in lower case, the snapshot as the board does.
const sameRepo = (a, b) => String(a).toLowerCase() === String(b).toLowerCase();

const isRecent = (event, now) => now - Date.parse(event.time) <= RECENT_MS; // false without a time

// The snapshot may not know this event yet. hopper writes the train's state first, so it knows all
// of the seconds before it was made. An event of the same second can move a train wrongly, until
// the next snapshot a second later.
const isNews = (event, made) => !(Date.parse(event.time) < Date.parse(made));

// The repos after an event of a train: the map moves before the next snapshot comes. An event that
// doesn't fit the train on the line changes nothing, and gives the same array back. No event says
// that a process works on a train now: it may have ended since, and only a snapshot knows.
// lib/hopper/cmd_depart.sh writes these events.
function applyEvent(repos, event) {
  const id = event.train;
  const at = repos.findIndex((r) => sameRepo(r.repo, event.repo));
  if (at < 0 || !id) return repos;
  const { train, last_train: past, platform } = repos[at];
  const text = String(event.text);
  const since = event.time || null;
  let { assembling } = repos[at];
  let next;
  if (event.kind === 'assembled') { // "train 20261212-7: o/app#12, o/app#14"
    const cars = [...text.matchAll(/#(\d+)/g)].map(([, n]) => Number(n))
      .map((pr) => platform.ready.find((car) => car.pr === pr) || { pr, title: null, item: null, url: null });
    const release = /#(\d+)$/.exec(event.ref);
    if (train || cars.length === 0 || !release || (past && past.id === id)) return repos;
    next = { id, phase: 'assembled', since, working: false, cars, release_pr: Number(release[1]) };
    assembling = null;
  } else {
    if (!train || train.id !== id) return repos;
    const stop = /^train \S+ at (\S+)$/.exec(text);
    const phases = { stop: stop && stop[1], merging: 'merge', shipped: 'finish' };
    const phase = Object.hasOwn(phases, event.kind) ? phases[event.kind] : null;
    if (event.kind === 'abandoned') next = null;
    else if (phase && phase !== train.phase) next = { ...train, phase, since };
    else return repos;
  }
  return repos.with(at, { ...repos[at], train: next, assembling });
}

// The first line of an event's text, at most 200 characters: a bump can carry a whole test log.
function brief(text) {
  const line = String(text || '').trim().split(/[\r\n]/)[0];
  return line.length > 200 ? `${line.slice(0, 199)}…` : line;
}

// The PRs that aren't at the platform any more. Its list is from the last train check, so until the
// next one it can still hold the open train's cars, or those of a train that shipped after it.
function leftPlatform({ platform, train, last_train: past }) {
  const gone = new Set(train ? train.cars.map((car) => car.pr) : []);
  if (past && past.status === 'shipped' && Date.parse(platform.checked_at) < Date.parse(past.when)) {
    for (const pr of past.cars) gone.add(pr);
  }
  return gone;
}
function waitingCars(repo) {
  const gone = leftPlatform(repo);
  return repo.platform.ready.filter((car) => !gone.has(car.pr));
}
function parkedCars(repo) {
  const gone = leftPlatform(repo);
  return repo.platform.parked.filter((car) => !gone.has(car.pr));
}

// ---- Which repos come first. docs/map.md describes the rule. ----

// How active a repo is. Group 1 has a train out or being put together, 2 has work moving, 3 has
// something queued or waiting for the owner, 4 is quiet. Ready cars and active items are two counts,
// never added up: a car's item can be in review too, be in another repo, or be shared with another
// car. Stopped departures don't matter here.
function activityOf(it) {
  const { repo, train, assembling, hopper, last_train: past } = it;
  const ready = waitingCars(it).length;
  const active = hopper.in_progress + hopper.in_review;
  const held = hopper.todo.held || {};
  const waits = hopper.queued > 0 || hopper.needs_you > 0 || held['needs-owner'] > 0 || held['owner-task'] > 0
    || parkedCars(it).length > 0 || (past !== null && past.status === 'revert-failed');
  return { repo, ready, active, group: train || assembling ? 1 : ready > 0 || active > 0 ? 2 : waits ? 3 : 4 };
}

// The busiest first: by group, then in group 2 by ready cars and then active items, in the others by
// the newest event, and last by name. `newest` has the time of each repo's newest event, by its name
// in lower case.
function rank(activities, newest) {
  const name = ({ repo }) => repo.toLowerCase();
  const time = (a) => newest.get(name(a)) || 0;
  return [...activities].sort((a, b) => a.group - b.group
    || (a.group === 2 ? b.ready - a.ready || b.active - a.active : time(b) - time(a))
    || (name(a) < name(b) ? -1 : 1));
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
// jump around. While `held` (the reader holds a line, or a shipped train still runs to its terminus)
// nothing moves, and the sort stays due.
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

const ageOf = ({ snap, at }, now) => snap.age_seconds + (now - at) / 1000;

// The last snapshot still says what hopper works on now. Otherwise the map keeps still, and says
// neither that a train is worked on nor that it waits. The board and the stream don't matter:
// hopper reads the trains on this machine.
function livenessKnown({ last, problem }, now) {
  return last !== null && !problem && !last.snap.stale && ageOf(last, now) <= OLD_SECONDS;
}

// How old the data is, and why it can't be trusted, if so: then the light is amber. `last` is
// {snap, at}, or null before the first snapshot; `stream` is {live, down}; times are in milliseconds.
function freshness({ last, opened, problem, stream }, now) {
  const down = stream.down ? 'The live stream is down, so the map is updated once a minute.' : '';
  const late = `No new snapshot for more than ${OLD_SECONDS} seconds.`;
  if (!last) return { text: 'Loading…', why: problem || down || (now - opened > OLD_SECONDS * 1000 ? late : '') };
  const { snap } = last;
  const age = ageOf(last, now);
  const read = snap.board ? Date.parse(snap.board.read_at) : NaN;
  const text = `${stream.live ? 'Live. ' : ''}Updated ${ago(age)}${Number.isNaN(read) ? '' : `, board read ${ago((now - read) / 1000)}`}`;
  const failed = snap.error || (snap.stale ? 'The last refresh failed.' : '') || (snap.board && snap.board.error);
  return { text, why: problem || down || failed || (age > OLD_SECONDS ? late : '') };
}
