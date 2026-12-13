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
const READY_DRAWN = 6;
const PARKED_DRAWN = 4;
const COLOURS = 6;
const $ = (id) => document.getElementById(id);
const svg = document.querySelector('svg');
const reduced = matchMedia('(prefers-reduced-motion: reduce)');

const opened = Date.now();
let last = null; // the newest snapshot and when it came
let repos = []; // its repos, those with trains on first
let plan = layout(0);
let selected = null; // a repo's name
let events = []; // newest first
const bumped = new Map(); // why an item was last bumped, by its ref in lower case
const seenCars = new Map(); // by repo, the cars of each train this page saw, by train id
const arcs = new Map(); // the bump arc of each repo that has one now
const trains = new Map(); // where each train is drawn, by repo and train id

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
const colour = (repo) => `line${repos.indexOf(repo) % COLOURS}`;
const find = (name) => repos.find((r) => sameRepo(r.repo, name));
const waiting = (repo) => waitingCars(repo, seenCars.get(repo.repo) || new Map());
function short(name) {
  const base = String(name).split('/').pop();
  return repos.filter((r) => sameRepo(r.repo.split('/').pop(), base)).length > 1 ? name : base;
}

// ---- The map ----

function drawMap() {
  svg.setAttribute('viewBox', `0 0 ${plan.width} ${plan.height}`);
  const zones = plan.zones.map((z) => [
    s('rect', { class: z.name === 'GitHub' ? 'zone' : 'zone mac', x: z.x, y: z.y, width: z.w, height: z.h, rx: 90 }),
    label(z.x + 60, z.y + 19, z.name, 'muted'), label(z.x + z.w - 60, z.y + 19, z.name, 'muted end'),
  ]);
  const { x, y, w, h: high } = plan.desk;
  redraw($('board'), ...zones.flat(),
    label(10, 24, 'Production', 'muted'), label(plan.width - 10, 24, 'Production', 'muted end'),
    ...repos.map((repo, i) => drawLine(repo, plan.lines[i])),
    s('rect', { class: 'desk', x, y, width: w, height: high, rx: 14 }),
    label(x + w / 2, y + 33, 'Desk', 'middle desk-words'), label(x + w / 2, y + 53, 'you are here', 'middle desk-note'));
}

function drawLine(repo, line) {
  const { right, y } = line;
  const path = `M${line.points.map((p) => p.join(' ')).join('L')}`;
  const [hopper, platform] = line.stations;
  const el = s('g', { class: `repo ${colour(repo)}${repo.repo === selected ? ' selected' : ''}` },
    s('path', { class: 'hit', d: path }), s('path', { class: 'casing', d: path }), s('path', { class: 'track', d: path }),
    repo.enabled ? null : s('path', { class: 'closed', d: path }));
  el.addEventListener('click', () => select(repo.repo));

  for (const station of line.stations.slice(1, -1)) {
    el.append(s('circle', { class: 'station', cx: station.x, cy: y, r: 6 }));
    if (repo.repo === selected) el.append(label(station.x, y + 21, station.name, 'middle small'));
  }

  // The hopper, and what is at it.
  const at = hopper.x;
  el.append(s('path', { class: 'funnel', d: `M${at - 24} ${y - 20}H${at + 24}L${at + 9} ${y + 14}H${at - 9}Z` }),
    label(at, y + 1, repo.hopper.queued, 'middle white'));
  if (repo.hopper.needs_you > 0) el.append(label(at, y - 28, `${repo.hopper.needs_you} need${repo.hopper.needs_you === 1 ? 's' : ''} you`, 'middle stop'));
  if (repo.lanes.length > 0) el.append(label(at, y + 30, `lane on ${repo.lanes.map((l) => number(l.ref)).join(', ')}`, 'middle small'));

  // The siding, with the cars no train can take.
  const { parked } = repo.platform;
  if (parked.length > 0) {
    const from = at + right * 30;
    const end = at + right * 92;
    el.append(s('path', { class: 'siding', d: `M${from} ${y}L${from + right * 14} ${y + 36}H${end}M${end} ${y + 28}V${y + 44}` }));
    parked.slice(0, PARKED_DRAWN).forEach((car, i) => el.append(box(car, `${car.reasons.join('; ')}`, 'parked', end - right * (9 + 13 * i), y + 36)));
    if (parked.length > PARKED_DRAWN) el.append(label(end + right * 5, y + 40, `+${parked.length - PARKED_DRAWN}`, right > 0 ? 'small' : 'small end'));
  }
  // Ready cars wait beside the line.
  const ready = waiting(repo);
  ready.slice(0, READY_DRAWN).forEach((car, i) => el.append(box(car, 'ready', 'ready', platform.x - right * 13 * i, y - 17)));
  if (ready.length > READY_DRAWN) el.append(label(platform.x + right * 9, y - 13, `+${ready.length - READY_DRAWN}`, right > 0 ? 'small' : 'small end'));

  drawTerminus(el, repo, line);
  return el;
}

function box(car, words, classes, x, y) {
  return link(s, car.url, s('rect', { class: `car ${classes}`, x: x - 5, y: y - 6, width: 10, height: 12, rx: 2 },
    s('title', {}, `#${car.pr}: ${words}`)));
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
  if (to) el.append(label(edge, y + 67, to.host || 'live site', `host ${side}`));
  else if (repo.merge_only) el.append(label(edge, y + 67, 'GitHub only', `host ${side}`));
  const commit = to ? (to.commit ? to.commit.slice(0, 7) : 'commit unknown') : '';
  const line = label(edge, y + (to || repo.merge_only ? 83 : 64), commit, `mono muted ${side}`);
  if (past) line.append(commit ? ' · ' : '', s('tspan', { class: past.tone }, past.text));
  el.append(line);
}

// ---- Trains: they slide when their station changes, and a redraw doesn't reset them. ----

function drawTrains() {
  const seen = new Set();
  const groups = repos.flatMap((repo, i) => {
    if (!repo.train) return [];
    const line = plan.lines[i];
    const { station } = stationOf(repo.train.phase);
    const goal = line.stations.find((x) => x.name === station).distance;
    const key = `${repo.repo} ${repo.train.id}`;
    seen.add(key);
    const train = trains.get(key) || { at: goal, goal };
    if (goal !== train.goal) Object.assign(train, { from: train.at, goal, start: performance.now() });
    trains.set(key, train);

    const cars = repo.train.cars;
    const parts = [s('path', { class: 'loco', d: 'M-11 -9H3L11 0L3 9H-11Z' }),
      ...cars.slice(0, CARS_DRAWN).map((pr) => link(s, pullURL(repo.repo, pr),
        s('rect', { class: 'car', x: -6, y: -9, width: 12, height: 18, rx: 2 }, s('title', {}, `#${pr}`))))];
    const words = label(0, 0, `train ${repo.train.id}${cars.length > CARS_DRAWN ? ` +${cars.length - CARS_DRAWN}` : ''}`, 'middle small');
    Object.assign(train, { line, parts, words });
    place(train);
    return [s('g', { class: colour(repo) }, ...parts, words)];
  });
  for (const key of trains.keys()) if (!seen.has(key)) trains.delete(key);
  redraw($('trains'), ...groups);
  requestAnimationFrame(slide);
}

function place({ line, parts, words, at }) {
  parts.forEach((part, i) => {
    const p = pointAt(line, at - (i === 0 ? 0 : 5 + 14 * i));
    part.setAttribute('transform', `translate(${p.x} ${p.y}) rotate(${p.angle})`);
  });
  const head = pointAt(line, at);
  words.setAttribute('x', head.x);
  words.setAttribute('y', head.y - 30);
}

let frame = 0;
function slide(now) {
  let moving = false;
  for (const train of trains.values()) {
    if (train.at === train.goal) continue;
    const t = reduced.matches ? 1 : Math.min(1, Math.max(0, (now - train.start) / SLIDE_MS));
    train.at = t === 1 ? train.goal : train.from + (train.goal - train.from) * t * t * (3 - 2 * t);
    place(train);
    moving ||= t < 1;
  }
  cancelAnimationFrame(frame);
  if (moving) frame = requestAnimationFrame(slide);
}

// One arc for all the cars of a repo that were bumped together, also when their events came one
// by one.
function drawBump(repo, refs) {
  const before = arcs.get(repo.repo);
  const all = [...new Set([...(before ? before.refs : []), ...refs])];
  if (before) before.el.remove();
  const { stations, y } = plan.lines[repos.indexOf(repo)];
  const [to, from] = stations;
  const middle = (from.x + to.x) / 2;
  const el = s('g', { class: 'bump' }, s('path', { d: `M${from.x} ${y - 10}Q${middle} ${y - 84} ${to.x} ${y - 24}` }),
    label(middle, y - 58, `${all.map(number).join(', ')} bumped`, 'middle stop'));
  const arc = { el, refs: all };
  arcs.set(repo.repo, arc);
  $('bumps').append(el);
  setTimeout(() => {
    el.remove();
    if (arcs.get(repo.repo) === arc) arcs.delete(repo.repo);
  }, BUMP_MS);
}

// ---- Under the map ----

function select(name) {
  selected = name;
  draw();
}

function drawTabs() {
  redraw($('tabs'), ...repos.map((repo) => {
    const tab = h('button', { type: 'button', class: colour(repo), 'data-key': repo.repo, 'aria-pressed': repo.repo === selected, title: repo.repo }, short(repo.repo));
    tab.addEventListener('click', () => select(repo.repo));
    return tab;
  }));
}

function drawCard() {
  const repo = find(selected);
  if (!repo) return redraw($('card'));
  const p = (words, classes) => h('p', { class: classes || '' }, words);
  const { hopper, platform, train, window: open, budget, destination: to } = repo;
  const signals = { off: ['Trains off', 'off'], stop: ['Departures are stopped', 'stop'] };
  const place = train ? (stationOf(train.phase).words === train.phase ? `Train ${train.id}: ${train.phase}` : `Train ${train.id} at ${stationOf(train.phase).words}`) : 'No train out';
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
    h('div', {}, h('h3', {}, 'Parked, needs you'), p(hopper.needs_you, hopper.needs_you > 0 ? 'big stop' : 'big'), p(todoWords(hopper.todo))),
    h('div', {}, h('h3', {}, 'On the line'),
      signals[repo.signal] ? p(...signals[repo.signal]) : null,
      repo.enabled ? [
        p(place), p(`${waiting(repo).length} car${waiting(repo).length === 1 ? '' : 's'} at the platform`),
        open ? p(open.open ? 'Window open' : `Window closed${open.reason ? `: ${open.reason}` : ''}`, open.open ? 'go' : 'wait') : null,
        budget ? p(`${budget.today} of ${budget.per_day} trains today`) : null,
        h('ul', {}, platform.parked.map((car) => h('li', {}, link(h, car.url, `#${car.pr}`), ` ${car.reasons.join('; ')}`))),
      ] : null),
    h('div', {}, h('h3', {}, 'Destination'), to ? [h('p', {}, h('strong', {}, to.host || 'live site')), p(to.commit ? to.commit.slice(0, 7) : 'commit unknown', 'mono')] : repo.merge_only ? [h('p', {}, h('strong', {}, 'GitHub only')), p('Trains end when they merge', 'muted')] : p('Not known', 'muted'),
      past ? p(past.text, past.tone) : null));
}

function drawNumbers() {
  const sum = (count) => repos.reduce((n, repo) => n + count(repo), 0);
  const need = sum((r) => r.hopper.needs_you);
  const cell = ([name, n, classes]) => h('div', {}, h('dt', {}, name), h('dd', { class: classes || '' }, n));
  $('numbers').replaceChildren(...[
    ['rolling', sum((r) => (r.train ? 1 : 0))], ['cars ready', sum((r) => waiting(r).length)],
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
    const ready = waiting(repo).length;
    if (repo.train) {
      const stopped = repo.signal === 'stop' || repo.train.phase === 'revert';
      out.push(row(repo, repo.train.release_pr ? link(h, pullURL(repo.repo, repo.train.release_pr), repo.train.id) : repo.train.id, repo.train.cars.length, stopped ? 'stop' : 'go', stationOf(repo.train.phase).words, 'now'));
    } else if (ready > 0) {
      const [tone, words] = { go: ['go', 'ready'], stop: ['stop', 'stopped'] }[repo.signal] || ['wait', 'waiting'];
      out.push(row(repo, 'next', ready, tone, words, ''));
    }
    if (repo.last_train) {
      const { id, status, when } = repo.last_train;
      done.push([Date.parse(when) || 0, row(repo, id, '', lastTrainWords(repo.last_train, Date.now()).tone, status === 'shipped' && repo.last_train.merge_only ? 'merged' : status, clock(when, Date.now()))]);
    }
  }
  redraw($('departures'), ...out, ...done.sort((a, b) => b[0] - a[0]).map(([, el]) => el));
}

const TONES = { shipped: 'go', bumped: 'wait', parked: 'wait', paused: 'wait', abandoned: 'wait', reverted: 'stop', stopped: 'stop', 'revert-failed': 'stop', 'push-refused': 'stop', 'post-deploy-failed': 'stop' };

function drawEvents(fresh) {
  $('events').replaceChildren(...events.map((event) => h('li', { class: fresh.includes(event) ? 'new' : '' },
    h('span', { class: 'mono muted' }, clock(event.time, Date.now())), ' ',
    h('span', { class: Object.hasOwn(TONES, event.kind) ? TONES[event.kind] : 'muted' }, h('span', { class: 'dot' }), ` ${event.kind || 'event'}`), ' ',
    h('strong', {}, event.repo ? short((find(event.repo) || event).repo) : ''), ` ${brief(event.text)}`)));
}

// ---- Reading ----

function draw() {
  drawMap();
  drawTrains();
  drawTabs();
  drawCard();
  drawNumbers();
  drawDepartures();
}

async function getJSON(url) {
  const res = await fetch(url, { signal: AbortSignal.timeout(FETCH_LIMIT_MS) });
  const body = await res.json();
  if (!res.ok) throw new Error(body.error || `the server answered ${res.status}`);
  return body;
}

const onPage = pageRepos();

function show(list) {
  repos = [...list].sort((a, b) => b.enabled - a.enabled);
  for (const { repo, train } of repos.filter((r) => r.train)) {
    if (!seenCars.has(repo)) seenCars.set(repo, new Map());
    seenCars.get(repo).set(train.id, train.cars);
  }
  plan = layout(repos.length);
  if (!find(selected)) selected = repos.length > 0 ? repos[0].repo : null;
  draw();
}

async function readSnapshot() {
  onPage.asked();
  const snap = await getJSON('/snapshot.json');
  last = { snap, at: Date.now() };
  const list = onPage.got(snap.repos, new Date().toDateString()); // the day, since times from other days show theirs
  if (!list) return;
  show(list);
  drawEvents([]);
}

function takeEvents(list, { first, reset }) {
  if (reset) events = [];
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
  if (after !== repos) show(after);
  else if (bumps.length > 0) drawCard();
  if (first) return; // those bumps weren't watched
  for (const repo of repos) {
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

const timing = { now: Date.now, later: (act, ms) => setTimeout(act, ms) };
const snapshots = refresher({ ...timing, read: readSnapshot });
const log = followLog({ ...timing, getJSON, connect: (url) => new EventSource(url), onEvents: takeEvents, onBack: snapshots.soon });

function visible() {
  for (const reader of [snapshots, log]) {
    if (document.hidden) reader.hide();
    else reader.show();
  }
}
document.addEventListener('visibilitychange', visible);
visible();
setInterval(() => {
  snapshots.tick();
  log.tick();
  showFreshness();
}, 1000);
