// Reads the snapshot and the events, and draws them. layout.js says where things go, and live.js
// when to read.
'use strict';

// Longer than the server can take: a refresh under way, 2 seconds, and one refresh more. A refresh is
// at most 60 s for hopper, 2 s to stop it and 5 s for the live commits.
const FETCH_LIMIT_MS = 150000;
const SLIDE_MS = 1500;
const BUMP_MS = 6000;
const EVENTS_SHOWN = 8;
const CARS_DRAWN = 8;
const SITE_DRAWN = 40; // characters; the card has all of it
const PARKED_DRAWN = 4;
const PARKED_LISTED = 5;
const $ = (id) => document.getElementById(id);
const svg = document.querySelector('svg');
const reduced = matchMedia('(prefers-reduced-motion: reduce)');
const phone = matchMedia('(max-width: 699.98px)'); // map.css has the same width

const opened = Date.now();
let last = null; // the newest snapshot and when it came
let repos = []; // its repos, the busiest first
let lined = []; // those with a line on the map; the rest are quiet
let ranked = null; // their order, from arrange()
let newest = new Map(); // the time of each repo's newest event
let plan = layout(0, '', phone.matches);
let selected = null; // a repo's name
let held = false; // the reader clicked it, so the order holds still
let events = []; // newest first
const bumped = new Map(); // why an item was last bumped, by its ref in lower case
const arcs = new Map(); // the bump arc of each repo that has one now
const unfolded = new Set(); // what the reader opened on the card, by key
const trains = new Map(); // where each train is drawn, by repo and train id
let spots = new Map(); // where each repo's ready cars were drawn
let known = false; // livenessKnown, when the map was last drawn
let timed = []; // texts that change as time passes: {el, say}
const cars = new Map(); // every car on the map, by its data-key: {el, words}
let tip = null; // the data-key of the car whose tooltip is open

// ---- Elements. Text from the board or the events log only ever becomes textContent. ----

function build(el, attrs, children) {
  for (const [name, value] of Object.entries(attrs || {})) el.setAttribute(name, value);
  el.append(...children.flat().filter((c) => c !== null && c !== undefined));
  return el;
}
const h = (tag, attrs, ...children) => build(document.createElement(tag), attrs, children);
const s = (tag, attrs, ...children) => build(document.createElementNS(svg.namespaceURI, tag), attrs, children);

function label(x, y, words, classes) {
  const el = s('text', { x, y, class: classes || '' });
  el.textContent = words;
  return el;
}

// Words at a place on the track: over or under it, or to its right when the line is upright.
function placeText(p, over, beside, words, classes) {
  return plan.upright ? label(p.x + BESIDE, p.y + beside, cut(words, BESIDE_CHARS), classes) : label(p.x, p.y + over, words, `middle ${classes}`);
}

// A link to GitHub, or just its content when the address is anything else.
function link(make, url, ...children) {
  const to = URL.canParse(url) ? new URL(url) : null;
  if (!to || to.protocol !== 'https:' || to.host !== 'github.com') return make === s ? s('g', {}, ...children) : h('span', {}, ...children);
  return make('a', { href: to.href, target: '_blank', rel: 'noopener noreferrer' }, ...children);
}
const pullURL = (repo, number) => `${$('source').origin}/${repo}/pull/${number}`;

// Put new content in, and keep the keyboard where it was.
function redraw(el, ...children) {
  const key = (node) => node.getAttribute('data-key') || node.getAttribute('href');
  const focused = el.contains(document.activeElement) ? key(document.activeElement) : null;
  el.replaceChildren(...children);
  if (!focused) return;
  const again = [...el.querySelectorAll('[data-key], a')].find((node) => key(node) === focused);
  if (again) again.focus({ preventScroll: true });
}

const number = (ref) => `#${String(ref).split('#').pop()}`;
const colour = (repo) => (ranked.colours.has(repo.repo) ? `line${ranked.colours.get(repo.repo)}` : 'noline');
const lineOf = (name) => plan.lines[ranked.lines.indexOf(name)]; // nothing for a quiet repo
const find = (name) => repos.find((r) => sameRepo(r.repo, name));
// Nothing slides when the user wants no motion, or when nobody knows what hopper works on now.
const still = () => reduced.matches || !known;
function short(name) {
  const base = String(name).split('/').pop();
  return repos.filter((r) => sameRepo(r.repo.split('/').pop(), base)).length > 1 ? name : base;
}

// Text that changes as time passes. `say` gives it.
function ticking(el, say) {
  el.textContent = say(Date.now());
  timed.push({ el, say });
  return el;
}

// ---- The tooltip, with a car's words: over it at once, for the pointer and the keyboard. ----

// A car on the map: a link to its PR that has its words as its name, too.
function drawCar(repo, car, shape) {
  const words = carWords(repo, car, known);
  const key = `car ${repo.repo} ${car.pr}`;
  const el = link(s, car.url === null ? pullURL(repo.repo, car.pr) : car.url, shape);
  if (!el.getAttribute('href')) build(el, { role: 'img', tabindex: 0 }, []);
  build(el, { 'data-key': key, 'aria-label': [words.title, words.detail].filter(Boolean).join(', ') }, []);
  cars.set(key, { el, words });
  return el;
}

function openTip(key) {
  tip = key;
  const { title, detail } = cars.get(key).words;
  $('tip').replaceChildren(...[title && h('strong', {}, title), h('span', {}, detail)].filter(Boolean));
  $('tip').hidden = false;
  placeTip();
}

function placeTip() {
  if (tip === null) return;
  const { left, top } = tipPlace(cars.get(tip).el.getBoundingClientRect(), $('tip').getBoundingClientRect(),
    { width: document.documentElement.clientWidth, height: document.documentElement.clientHeight });
  $('tip').style.left = `${left}px`;
  $('tip').style.top = `${top}px`;
}

function closeTip() {
  tip = null;
  $('tip').hidden = true;
}

// The car that this element is part of, or null.
function carAt(target) {
  const el = target && target.closest ? target.closest('[data-key]') : null;
  const key = el && el.getAttribute('data-key');
  return key && cars.has(key) && cars.get(key).el === el ? key : null;
}

let restoring = false; // the page moves the focus, not the user
svg.addEventListener('pointerover', (event) => {
  const key = carAt(event.target);
  if (key !== null && key !== tip) openTip(key);
});
const pointerLeft = (event) => {
  const to = event.relatedTarget;
  if (tip !== null && carAt(to) !== tip && !$('tip').contains(to)) closeTip();
};
svg.addEventListener('pointerout', pointerLeft);
$('tip').addEventListener('pointerleave', pointerLeft);
svg.addEventListener('focusin', (event) => {
  const key = carAt(event.target);
  if (key !== null && !restoring && event.target.matches(':focus-visible')) openTip(key);
});
svg.addEventListener('focusout', () => {
  if (!restoring) closeTip();
});
document.addEventListener('keydown', (event) => {
  if (event.key !== 'Escape') return;
  if (tip !== null) closeTip();
  else if (held) select(selected); // lets go of it
});
document.addEventListener('scroll', placeTip, { capture: true, passive: true });
addEventListener('resize', placeTip);

// ---- The map ----

// Draw the lines and then the trains, and keep the focus and the tooltip on their car: it can go
// from the one to the other.
function drawBoard() {
  const focused = carAt(document.activeElement);
  const before = spots;
  restoring = true;
  cars.clear();
  drawMap();
  drawTrains(before);
  if (focused !== null && cars.has(focused)) cars.get(focused).el.focus({ preventScroll: true });
  restoring = false;
  if (tip !== null && cars.has(tip)) openTip(tip);
  else closeTip();
}

function drawMap() {
  spots = new Map();
  svg.setAttribute('viewBox', `0 0 ${plan.width} ${plan.height}`);
  const note = (words) => ({ x, y, end }) => label(x, y, words, end ? 'muted end' : 'muted');
  const zones = plan.zones.map((z) => [
    s('rect', { class: `zone ${z.kind}`, x: z.x, y: z.y, width: z.w, height: z.h, rx: z.rx }), ...z.labels.map(note(z.name)),
  ]);
  $('board').replaceChildren(...zones.flat(), ...plan.notes.map(note('Production')),
    ...lined.map((repo) => drawLine(repo, lineOf(repo.repo))), ...(plan.desk ? drawDesk(plan.desk) : []));
}

const drawDesk = ({ x, y, w, h: high }) => [s('rect', { class: 'desk', x, y, width: w, height: high, rx: 14 }),
  label(x + w / 2, y + 33, 'Desk', 'middle desk-words'), label(x + w / 2, y + 53, 'you are here', 'middle desk-note')];

const pathOf = (points) => `M${points.map((p) => p.join(' ')).join('L')}`;

function drawLine(repo, line) {
  const { right, y } = line;
  const { upright } = plan;
  const path = pathOf(line.points);
  const [hopper, platform] = line.stations;
  const el = s('g', { class: `repo ${colour(repo)}${repo.repo === selected ? ' selected' : ''}` },
    upright ? s('rect', { class: 'strip', x: 0, y: line.top, width: plan.width, height: STRIP.h }) : null,
    // The part beside the desk has an area of its own: the lines are close together there.
    line.points.length > 2 ? s('path', { class: 'hit near', d: pathOf(line.points.slice(0, -1)) }) : null,
    s('path', { class: 'hit', d: pathOf(line.points.slice(-2)) }), s('path', { class: 'casing', d: path }), s('path', { class: 'track', d: path }),
    repo.enabled ? null : s('path', { class: 'closed', d: path }));
  el.addEventListener('click', (event) => {
    if (event.target.closest('a')) return; // a car's link only opens its page
    select(repo.repo);
    if (plan.upright) $('card').scrollIntoView({ behavior: reduced.matches ? 'auto' : 'smooth' }); // it can be far below
  });

  for (const station of line.stations.slice(1, -1)) {
    el.append(s('circle', { class: 'station', cx: station.x, cy: station.y, r: 6 }));
    if (repo.repo === selected) el.append(placeText(station, 21, 4, station.name, 'small'));
  }

  // The hopper, and what is at it.
  const at = hopper.x;
  el.append(s('path', { class: 'funnel', d: `M${at - 24} ${y - 20}H${at + 24}L${at + 9} ${y + 14}H${at - 9}Z` }),
    label(at, y + 1, repo.hopper.queued, 'middle white'));
  if (repo.hopper.needs_you > 0) el.append(placeText(hopper, -28, -6, `${repo.hopper.needs_you} need${repo.hopper.needs_you === 1 ? 's' : ''} you`, 'stop'));
  if (repo.lanes.length > 0) el.append(placeText(hopper, 30, 10, `lane on ${repo.lanes.map((l) => number(l.ref)).join(', ')}`, 'small'));

  // The siding, with the cars no train can take.
  const parked = parkedCars(repo);
  if (parked.length > 0) {
    const spot = (a, b) => spotOn(line, hopper, a, b);
    const to = (...ab) => ab.map(([a, b]) => spot(a, b)).map((p) => `${p.x} ${p.y}`).join('L');
    const far = line.siding;
    el.append(s('path', { class: 'siding', d: `M${to([30, 0], [44, far], [92, far])}M${to([92, far - 8], [92, far + 8])}` }));
    parked.slice(0, PARKED_DRAWN).forEach((car, i) => {
      const { x, y: high } = spot(83 - 13 * i, far);
      el.append(box(repo, car, 'parked', x, high));
    });
    if (parked.length > PARKED_DRAWN) {
      const p = upright ? spot(92, far + 12) : spot(97, far);
      el.append(label(p.x, p.y + 4, `+${parked.length - PARKED_DRAWN}`, upright || right < 0 ? 'small end' : 'small'));
    }
  }
  // Ready cars wait beside the line.
  const ready = waitingCars(repo);
  const places = berths(line, ready);
  spots.set(repo.repo, places);
  ready.slice(0, READY_DRAWN).forEach((car) => el.append(box(repo, car, 'ready', places.get(car.pr).x, places.get(car.pr).y)));
  if (ready.length > READY_DRAWN) {
    const p = upright ? spotOn(line, platform, 4, 26) : spotOn(line, platform, 9, 13);
    el.append(label(p.x, p.y, `+${ready.length - READY_DRAWN}`, upright || right < 0 ? 'small end' : 'small'));
  }

  // A train being put together: its tests take a while, and its cars still wait.
  if (repo.assembling && known) {
    el.append(pulse(platform.x, platform.y));
    if (upright) { // two lines: one is too narrow
      el.append(placeText(platform, 0, 16, `assembling ${repo.assembling.id}`, 'small'),
        ticking(placeText(platform, 0, 28, '', 'small'), (now) => minutes(repo.assembling.since, now)));
    } else el.append(ticking(placeText(platform, -42, 0, '', 'small'), (now) => assemblingWords(repo.assembling, now)));
  }

  (upright ? drawUprightTerminus : drawTerminus)(el, repo, line);
  return el;
}

const pulse = (x, y) => s('circle', { class: 'pulse', cx: x, cy: y, r: 11 });

function box(repo, car, classes, x, y) {
  return drawCar(repo, car, s('rect', { class: `car ${classes}`, x: x - 5, y: y - 6, width: 10, height: 12, rx: 2 }));
}

function drawTerminus(el, repo, { stations, right, y }) {
  const edge = right > 0 ? plan.width - 8 : 8;
  const side = right > 0 ? 'end' : '';
  const stop = stations.at(-1).x;
  const name = label(edge - right * 10, y + 42, short(repo.repo), `white ${side}`);
  const wide = Math.min(260, 20 + 7.6 * name.textContent.length);
  el.append(s('rect', { class: 'station', x: stop - 8, y: y - 12, width: 16, height: 24, rx: 5 }),
    s('rect', { class: 'pill', x: right > 0 ? edge - wide : edge, y: y + 27, width: wide, height: 22, rx: 11 }), name);
  const past = repo.last_train ? lastTrainWords(repo.last_train, Date.now()) : null;
  const to = repo.destination;
  if (repo.signal === 'stop') el.append(label(stop, y - 20, 'stopped', `stop ${side}`));
  // Close together: the words of a train on the next row start right below.
  const live = to ? liveWords(to, SITE_DRAWN) : repo.merge_only ? 'GitHub only' : '';
  if (live) el.append(label(edge, y + 59, live, `small ${side}`));
  if (past) el.append(label(edge, y + (live ? 71 : 59), past.text, `small ${past.tone} ${side}`));
}

// The same below an upright line, in short: the card has all of it.
function drawUprightTerminus(el, repo, { stations }) {
  const { x, y } = stations.at(-1);
  const left = 12;
  const name = label(left + 10, y + 37, cut(short(repo.repo), BESIDE_CHARS), 'white');
  el.append(s('rect', { class: 'station', x: x - 12, y: y - 8, width: 24, height: 16, rx: 5 }),
    s('rect', { class: 'pill', x: left, y: y + 22, width: 20 + 7.6 * name.textContent.length, height: 22, rx: 11 }), name);
  if (repo.signal === 'stop') el.append(label(x - 18, y + 4, 'stopped', 'stop end'));
  const { last_train: past, destination: to } = repo;
  const live = to ? liveWords(to, 28) : repo.merge_only ? 'GitHub only' : '';
  if (live) el.append(label(left, y + 59, cut(live, UNDER_CHARS), 'small'));
  if (!past) return;
  const { said, tone } = lastTrainWords(past, Date.now());
  const words = [said, clock(past.when, Date.now())].filter(Boolean).join(', ');
  el.append(label(left, y + (live ? 71 : 59), cut(words, UNDER_CHARS), `small ${tone}`));
}

// ---- Trains: they slide when their station changes, and a redraw doesn't reset them. Their cars
// slide from the platform onto the track, and a train that shipped runs on to the terminus. ----

const nameOf = (repo) => `${repo.repo} ${repo.train.id}`;

// The repo of a shipped train that still runs to the terminus, else null. A train at rest there has
// arrived: `at` and `goal` move together when its line does, so they stay equal.
function runningOut(name, train) {
  const now = find(train.repo.repo);
  const past = now && now.last_train;
  if (!past || past.id !== train.repo.train.id || past.status !== 'shipped' || (now.train && nameOf(now) === name)) return null;
  return lineOf(now.repo) && !still() && (train.station !== 'Terminus' || train.at !== train.goal) ? now : null;
}

function drawTrains(before) {
  const out = lined.filter((repo) => repo.train);
  const names = new Set(out.map(nameOf));
  for (const [name, train] of trains) {
    if (names.has(name)) continue;
    const now = runningOut(name, train);
    if (now) {
      out.push({ ...now, train: { ...train.repo.train, phase: 'finish', since: null, working: true } });
      train.leaving = true;
    } else trains.delete(name);
  }
  $('trains').replaceChildren(...out.map((repo) => drawTrain(repo, before.get(repo.repo))));
  requestAnimationFrame(slide);
}

function drawTrain(repo, waited) {
  const line = lineOf(repo.repo);
  const { phase, working, id } = repo.train;
  const { from, to } = stretch(line, phase);
  const goal = to.distance;
  const hopper = line.stations[0].distance;
  const name = nameOf(repo);
  let train = trains.get(name);
  if (!train) {
    train = { at: goal, from: goal, goal, station: to.name, hopper, boarding: null };
    // A train this page saw being put together.
    if (to.name === 'Platform' && !still() && waited && repo.train.cars.some((car) => waited.has(car.pr))) {
      train.boarding = { start: performance.now(), order: [...waited.keys()].map((pr) => ({ pr })), part: 0 };
    }
    trains.set(name, train);
  }
  // On another row the same station is at another distance: go along with the line, don't slide.
  for (const part of ['at', 'from', 'goal']) train[part] += hopper - train.hopper;
  train.hopper = hopper;
  if (to.name !== train.station) Object.assign(train, { from: train.at, goal, station: to.name, start: performance.now() });
  if (train.boarding) { // from the platform of the line where it is now
    const places = berths(line, train.boarding.order);
    train.boarding.from = repo.train.cars.map((car) => places.get(car.pr) || null);
  }

  const parts = [s('path', { class: 'loco', d: 'M-11 -9H3L11 0L3 9H-11Z' }),
    ...repo.train.cars.slice(0, CARS_DRAWN).map((car) => drawCar(repo, car, s('rect', { class: 'car', x: -6, y: -9, width: 12, height: 18, rx: 2 })))];
  const more = repo.train.cars.length - CARS_DRAWN;
  const anchor = plan.upright ? 'small' : 'middle small';
  const words = [label(0, 0, `train ${id}${more > 0 ? ` +${more}` : ''}`, anchor),
    ticking(label(0, 0, '', anchor), (now) => (plan.upright ? cut(trainWords(repo.train, now, known), BESIDE_CHARS) : trainWords(repo.train, now, known)))];
  const moves = known && working && !train.leaving;
  const el = s('g', { class: colour(find(repo.repo)) },
    moves ? [s('path', { class: 'flow', d: `M${from.x} ${from.y}L${to.x} ${to.y}` }), pulse(to.x, to.y)] : [], ...parts, ...words);
  Object.assign(train, { repo, line, parts, words, el });
  place(train);
  return el;
}

const ease = (t) => t * t * (3 - 2 * t);

function place({ line, parts, words, at, station, boarding }) {
  parts.forEach((part, i) => {
    const p = pointAt(line, at - (i === 0 ? 0 : 5 + 14 * i));
    const berth = boarding && i > 0 ? boarding.from[i - 1] : null;
    const x = berth ? berth.x + (p.x - berth.x) * boarding.part : p.x;
    const y = berth ? berth.y + (p.y - berth.y) * boarding.part : p.y;
    part.setAttribute('transform', `translate(${x} ${y}) rotate(${p.angle})`);
  });
  const head = pointAt(line, at);
  if (plan.upright) { // under the station's name, but over the Terminus, which has its own words below
    const low = station === 'Terminus' ? -20 : 16;
    words.forEach((el, i) => build(el, { x: head.x + BESIDE, y: head.y + low + 12 * i }, []));
    return;
  }
  const high = at <= line.stations[1].distance + 1 ? 56 : 42; // over the hopper's words, beside the platform
  words.forEach((el, i) => {
    el.setAttribute('x', Math.max(75, Math.min(plan.width - 75, head.x)));
    el.setAttribute('y', head.y - high + 12 * i);
  });
}

let frame = 0;
function slide(now) {
  let moving = false;
  let arrived = false;
  const progress = (start) => (still() ? 1 : Math.min(1, Math.max(0, (now - start) / SLIDE_MS)));
  for (const [name, train] of trains) {
    if (train.at === train.goal && !train.boarding) continue;
    if (train.boarding) {
      const t = progress(train.boarding.start);
      train.boarding.part = ease(t);
      if (t === 1) train.boarding = null;
      else moving = true;
    }
    if (train.at !== train.goal) {
      const t = progress(train.start);
      train.at = t === 1 ? train.goal : train.from + (train.goal - train.from) * ease(t);
      if (t < 1) moving = true;
    }
    place(train);
    if (train.leaving && train.at === train.goal) {
      arrive(name, train);
      arrived = true;
    }
  }
  placeTip();
  cancelAnimationFrame(frame);
  if (moving) frame = requestAnimationFrame(slide);
  if (arrived) resort(); // it waited for this
}

// A shipped train has reached the terminus, and is gone.
function arrive(name, { el, repo }) {
  trains.delete(name);
  el.remove();
  for (const { pr } of repo.train.cars) {
    const key = `car ${repo.repo} ${pr}`;
    if (cars.has(key) && el.contains(cars.get(key).el)) cars.delete(key);
  }
  if (tip !== null && !cars.has(tip)) closeTip();
}

// One arc for all the cars of a repo that were bumped together, also when their events came one
// by one.
function drawBump(repo, refs) {
  const before = arcs.get(repo.repo);
  const all = [...new Set([...(before ? before.refs : []), ...refs])];
  if (before) before.el.remove();
  const path = s('path');
  const words = label(0, 0, '');
  const el = s('g', { class: 'bump' }, path, words);
  const arc = { el, path, words, refs: all };
  placeArc(arc, lineOf(repo.repo));
  arcs.set(repo.repo, arc);
  $('bumps').append(el);
  setTimeout(() => {
    el.remove();
    if (arcs.get(repo.repo) === arc) arcs.delete(repo.repo);
  }, BUMP_MS);
}

function placeArc({ path, words, refs }, line) {
  const [to, from] = line.stations;
  const middle = { x: (from.x + to.x) / 2, y: (from.y + to.y) / 2 };
  const [start, bend, end] = [spotOn(line, from, 0, 10), spotOn(line, middle, 0, 84), spotOn(line, to, 0, plan.upright ? 30 : 24)];
  build(path, { d: `M${start.x} ${start.y}Q${bend.x} ${bend.y} ${end.x} ${end.y}` }, []);
  const said = `${refs.map(number).join(', ')} bumped`;
  words.textContent = plan.upright ? cut(said, 26) : said; // bold, so fewer fit
  build(words, plan.upright ? { x: middle.x + BESIDE, y: middle.y, class: 'stop' } : { x: middle.x, y: middle.y - 58, class: 'middle stop' }, []);
}

// The lines moved: so do the arcs, and those of a repo without a line go.
function moveArcs() {
  for (const [name, arc] of arcs) {
    const line = lineOf(name);
    if (line) placeArc(arc, line);
    else {
      arc.el.remove();
      arcs.delete(name);
    }
  }
}

// ---- Under the map ----

function select(name) {
  ({ selected, held } = clicked({ selected, held }, name));
  resort();
}

// Put the repos in order, when a new sort is due and nothing holds it, and draw everything.
function resort() {
  known = isKnown();
  if (phone.matches !== plan.upright) { // turned: the trains are at once where they were going
    for (const train of trains.values()) Object.assign(train, { at: train.goal, from: train.goal, boarding: null });
  }
  const running = [...trains].some(([name, train]) => runningOut(name, train));
  ranked = arrange(ranked, repos.map((repo) => activityOf(repo)), newest, held || running);
  repos = [...ranked.lines, ...ranked.quiet].map((name) => repos.find((r) => r.repo === name));
  lined = repos.slice(0, ranked.lines.length);
  plan = layout(lined.length, last?.snap.machine, phone.matches);
  moveArcs();
  if (selected === null && repos.length > 0) selected = repos[0].repo;
  draw();
}

function drawTabs() {
  const tab = (repo) => {
    const chosen = repo.repo === selected;
    const button = h('button', { type: 'button', class: colour(repo), 'data-key': repo.repo, 'aria-current': chosen, 'aria-pressed': chosen && held, title: repo.repo },
      short(repo.repo), repo.signal === 'stop' ? ' · stopped' : null);
    button.addEventListener('click', () => select(repo.repo));
    return button;
  };
  const quiet = repos.slice(lined.length);
  redraw($('tabs'), ...lined.map(tab), ...(quiet.length > 0
    ? [h('div', { id: 'quiet', role: 'group', 'aria-label': 'Quiet repos' }, h('span', { class: 'muted' }, `Quiet (${quiet.length})`), quiet.map(tab))] : []));
  const note = held ? `The order is held while you read ${short(selected)}. Click it again or press Escape to let go.` : '';
  if ($('held').textContent !== note) $('held').textContent = note;
}

// A part of the card behind a tap. It stays open when the card is drawn again.
function fold(key, summary, ...inside) {
  const el = h('details', unfolded.has(key) ? { open: '' } : {}, h('summary', { 'data-key': key }, summary), ...inside);
  el.addEventListener('toggle', () => {
    if (!el.isConnected) return;
    if (el.open) unfolded.add(key);
    else unfolded.delete(key);
  });
  return el;
}

function parkedList(repo, parked) {
  const row = (car) => {
    const [first = '', ...more] = plainReasons(car.reasons);
    const words = [car.title ? ` ${car.title}` : '', h('span', { class: 'muted' }, ` ${car.title && first ? '· ' : ''}${first}`)];
    return h('li', {}, link(h, car.url === null ? pullURL(repo.repo, car.pr) : car.url, `#${car.pr}`), more.length === 0 ? h('span', {}, ...words)
      : fold(`${repo.repo} ${car.pr}`, [...words, h('span', { class: 'muted' }, ` +${more.length} more`)], h('ul', {}, more.map((why) => h('li', {}, why)))));
  };
  const rest = parked.slice(PARKED_LISTED);
  return [h('ul', { class: 'parked-cars' }, parked.slice(0, PARKED_LISTED).map(row)),
    rest.length > 0 ? fold(`${repo.repo} rest`, `${rest.length} more parked car${rest.length === 1 ? '' : 's'}`, h('ul', { class: 'parked-cars' }, rest.map(row))) : null];
}

function drawCard() {
  const repo = find(selected);
  if (!repo) return redraw($('card'));
  const p = (words, classes) => h('p', { class: classes || '' }, words);
  const { hopper, train, assembling, window: open, budget, destination: to } = repo;
  const signals = { off: ['Trains off', 'off'], stop: ['Departures are stopped', 'stop'] };
  const ready = waitingCars(repo);
  const parked = parkedCars(repo);
  const place = train ? ticking(p(''), (now) => `Train ${train.id}: ${trainWords(train, now, known)}`)
    : assembling && known ? ticking(p(''), (now) => `No train out, ${assemblingWords(assembling, now)}`) : p('No train out');
  const list = (all, why) => h('ul', {}, all.map((car) => h('li', {}, link(h, car.url === null ? pullURL(repo.repo, car.pr) : car.url, `#${car.pr}`),
    car.title ? ` ${car.title}` : '', why && why(car) ? h('span', { class: 'muted' }, ` ${car.title ? '· ' : ''}${why(car)}`) : null)));
  const past = repo.last_train ? lastTrainWords(repo.last_train, Date.now()) : null;
  return redraw($('card'),
    h('div', {}, h('h3', {}, 'In the hopper'), p(hopper.queued, 'big'),
      p(`${hopper.in_progress} in progress, ${hopper.in_review} in review`),
      repo.lanes.map((lane) => p(`${lane.lane || 'A lane'} is on ${number(lane.ref)}`)),
      h('ul', {}, hopper.next.slice(0, 3).map((item) => {
        const why = bumped.get(item.ref.toLowerCase());
        return h('li', {}, link(h, item.url, number(item.ref)), ` ${item.title}`, why ? p(why, 'stop') : null);
      })),
      (hopper.waiting_items || []).map((item) => h('p', { class: 'muted', title: item.title }, link(h, item.url, number(item.ref)), ` ${waitingWords(item, repo.repo)}`))),
    h('div', {}, h('h3', {}, 'Needs you'), p(hopper.needs_you, hopper.needs_you > 0 ? 'big stop' : 'big'),
      p(`item${hopper.needs_you === 1 ? '' : 's'} with the status Needs you`),
      p('Still in Todo, not counted above:', 'muted'), h('ul', {}, todoWords(hopper.todo).map((words) => h('li', {}, words)))),
    h('div', {}, h('h3', {}, 'On the line'),
      signals[repo.signal] ? p(...signals[repo.signal]) : null,
      // Turning trains off doesn't end the one that is out.
      train || repo.enabled ? place : null, train ? list(train.cars, (car) => changedWords(repo.platform, car)) : null,
      repo.enabled ? [
        p(`${ready.length} car${ready.length === 1 ? '' : 's'} at the platform`), list(ready, (car) => testedWords(repo, car, known)),
        open ? p(open.open ? 'Window open' : `Window closed${open.reason ? `: ${open.reason}` : ''}`, open.open ? 'go' : 'wait') : null,
        budget ? p(`${budget.today} of ${budget.per_day} trains today`) : null,
        ...(parked.length > 0 ? [p(`${parked.length} parked car${parked.length === 1 ? '' : 's'}`), ...parkedList(repo, parked)] : []),
      ] : null),
    h('div', {}, h('h3', {}, 'Destination'), to ? p(liveWords(to)) : repo.merge_only ? [h('p', {}, h('strong', {}, 'GitHub only')), p('Trains end when they merge', 'muted')] : p('Not known', 'muted'),
      past ? p(past.text, past.tone) : null));
}

function drawNumbers() {
  const sum = (count) => repos.reduce((n, repo) => n + count(repo), 0);
  const need = sum((r) => r.hopper.needs_you);
  const cell = ([name, n, classes]) => h('div', {}, h('dt', {}, name), h('dd', { class: classes || '' }, n));
  $('numbers').replaceChildren(...[
    ['rolling', sum((r) => (r.train ? 1 : 0))], ['cars ready', sum((r) => waitingCars(r).length)],
    ['need you', need, need > 0 ? 'stop' : ''], ['merged today', sum((r) => (r.budget ? r.budget.today : 0))],
  ].map(cell));
}

function drawDepartures() {
  const row = (repo, id, cars, tone, words, when) => h('tr', {}, h('td', { class: 'mono' }, id),
    h('td', { title: repo.repo }, h('span', { class: `dot linedot ${colour(repo)}` }), short(repo.repo)), h('td', {}, cars),
    h('td', { class: tone }, h('span', { class: 'dot' }), words), h('td', { class: 'mono' }, when));
  const out = [];
  const done = [];
  for (const repo of repos.filter((r) => r.enabled)) {
    const ready = waitingCars(repo).length;
    const { assembling } = repo;
    if (repo.train) {
      const stopped = repo.signal === 'stop' || repo.train.phase === 'revert';
      out.push(row(repo, repo.train.release_pr ? link(h, pullURL(repo.repo, repo.train.release_pr), repo.train.id) : repo.train.id, repo.train.cars.length, stopped ? 'stop' : 'go', stationOf(repo.train.phase).words, 'now'));
    } else if (assembling && known) {
      out.push(row(repo, assembling.id, assembling.testing.length || ready, 'go', 'assembling', 'now'));
    } else if (ready > 0) {
      const [tone, words] = { go: ['go', 'ready'], stop: ['stop', 'stopped'] }[repo.signal] || ['wait', 'waiting'];
      out.push(row(repo, 'next', ready, tone, words, ''));
    }
    if (repo.last_train) {
      const { id, when } = repo.last_train;
      const { said, tone } = lastTrainWords(repo.last_train, Date.now());
      done.push([Date.parse(when) || 0, row(repo, id, '', tone, said, clock(when, Date.now()))]);
    }
  }
  redraw($('departures'), ...out, ...done.sort((a, b) => b[0] - a[0]).map(([, el]) => el));
}

const TONES = { shipped: 'go', bumped: 'wait', parked: 'wait', paused: 'wait', abandoned: 'muted', reverted: 'stop', stopped: 'stop', 'revert-failed': 'stop', 'push-refused': 'stop', 'refresh-failed': 'stop', 'post-deploy-failed': 'stop' };

function drawEvents(fresh) {
  $('events').replaceChildren(...events.map((event) => h('li', { class: fresh.includes(event) ? 'new' : '' },
    h('span', { class: 'mono muted' }, clock(event.time, Date.now())), ' ',
    h('span', { class: Object.hasOwn(TONES, event.kind) ? TONES[event.kind] : 'muted' }, h('span', { class: 'dot' }), ` ${event.kind || 'event'}`), ' ',
    h('strong', {}, event.repo ? short((find(event.repo) || event).repo) : ''), ` ${brief(event.text)}`)));
}

// ---- Reading ----

function draw() {
  timed = [];
  known = isKnown();
  drawBoard();
  drawTabs();
  drawCard();
  drawNumbers();
  drawDepartures();
}

async function getJSON(url) {
  const res = await fetch(url, { signal: AbortSignal.timeout(FETCH_LIMIT_MS) });
  if (res.status === 401) { // on the local network, after 90 days or hopper map --new-token; the answer is a page
    throw new Error(`this device is no longer let in; open the link that hopper map --link --port ${location.port || 80} prints`);
  }
  const body = await res.json();
  if (!res.ok) throw new Error(body.error || `the server answered ${res.status}`);
  return body;
}

const onPage = pageRepos();
const isKnown = () => livenessKnown({ last, problem: snapshots.state().problem }, Date.now());

function show(list) {
  repos = list;
  if (!repos.some((r) => r.repo === selected)) {
    selected = null;
    held = false;
  }
  resort();
}

async function readSnapshot() {
  onPage.asked();
  const snap = await getJSON('/snapshot.json');
  if (snap.v !== FORMAT) throw new Error('The map was updated since you opened this page. Reload it.');
  last = { snap, at: Date.now() };
  const list = onPage.got(snap, new Date().toDateString()); // the day, since times from other days show theirs
  if (!list) return;
  show(list);
  drawEvents([]);
}

function takeEvents(list, { first, reset }) {
  if (reset) events = [];
  newest = newestEvents(reset ? new Map() : newest, list);
  const bumps = list.filter((e) => e.kind === 'bumped' && e.ref);
  for (const event of bumps) bumped.set(String(event.ref).toLowerCase(), brief(event.text));
  const fresh = shownEvents(list).reverse();
  events = [...fresh, ...events].slice(0, EVENTS_SHOWN);
  drawEvents(first || reset ? [] : fresh);
  const now = Date.now();
  // The first events are mostly in the first snapshot already, but one written while the page opened
  // may not be, and the stream, which starts after it, won't send it again.
  if (!first || list.some((event) => isRecent(event, now))) snapshots.soon();
  const after = onPage.moved(repos, list, now);
  const again = first && ranked !== null; // the snapshot came first and was sorted without any event
  if (again) ranked.groups.clear();
  if (again || after !== repos) show(after);
  else if (bumps.length > 0) drawCard();
  if (first) return; // those bumps weren't watched
  for (const repo of lined) {
    const refs = bumps.filter((e) => isRecent(e, now) && sameRepo(e.repo, repo.repo)).map((e) => e.ref);
    if (refs.length > 0) drawBump(repo, refs);
  }
}

function showFreshness() {
  const now = Date.now();
  const stream = log.state();
  const { text, why } = freshness({ last, opened, problem: snapshots.state().problem || stream.problem, stream }, now);
  $('clock').textContent = new Date(now).toTimeString().slice(0, 8);
  $('fresh').textContent = text;
  if ($('why').textContent !== why) $('why').textContent = why;
  $('light').classList.toggle('amber', why !== '');
}

// Draw again when that changed: after each answer, and when the last one gets old.
function checkKnown() {
  if (last && isKnown() !== known) resort(); // also ends a wait for a train that can't slide now
}

// Once a second.
function showTime() {
  checkKnown();
  for (const { el, say } of timed) {
    const words = say(Date.now());
    if (el.textContent !== words) el.textContent = words;
  }
}

const timing = { now: Date.now, later: (act, ms) => setTimeout(act, ms) };
const snapshots = refresher({ ...timing, read: readSnapshot, after: checkKnown });
const log = followLog({ ...timing, getJSON, connect: (url) => new EventSource(url), onEvents: takeEvents, onBack: snapshots.soon });

function visible() {
  for (const reader of [snapshots, log]) {
    if (document.hidden) reader.hide();
    else reader.show();
  }
}
document.addEventListener('visibilitychange', visible);
phone.addEventListener('change', () => {
  if (last) resort();
});
visible();
setInterval(() => {
  snapshots.tick();
  log.tick();
  showFreshness();
  showTime();
}, 1000);
