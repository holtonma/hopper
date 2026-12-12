// A plain view of the snapshot, as text, until the drawn map replaces it.
'use strict';

const REFRESH_MS = 5000;
const EVENTS_SHOWN = 20;
const $ = (id) => document.getElementById(id);

const SIGNALS = {
  go: 'Trains can leave',
  wait: 'Trains are waiting',
  stop: 'Departures are stopped',
  off: 'Trains are off',
};

let cursor = null; // the events log's line we have read to
let events = []; // newest first
let last = null; // the last snapshot, and when it came
let problem = ''; // why the last request failed

// Text from the board or the events log is data: it only ever becomes textContent.
function line(tag, text, className) {
  const el = document.createElement(tag);
  el.textContent = text;
  if (className) el.className = className;
  return el;
}

async function getJSON(url) {
  const res = await fetch(url);
  const body = await res.json();
  if (!res.ok) throw new Error(body.error || `the server answered ${res.status}`);
  return body;
}

// #12 for an item of the card's own repo, else the whole ref.
function shortRef(ref, repo) {
  const [owner, number] = ref.split('#');
  return owner.toLowerCase() === repo.toLowerCase() ? `#${number}` : ref;
}

function repoCard(repo) {
  const el = document.createElement('article');
  const h = repo.hopper;
  el.append(
    line('h2', repo.repo),
    line('p', SIGNALS[repo.signal] || repo.signal, repo.signal in SIGNALS ? repo.signal : ''),
    line('p', `${h.queued} queued, ${h.in_progress} in progress, ${h.in_review} in review`),
  );
  if (h.needs_you > 0) el.append(line('p', `Needs you: ${h.needs_you}`, 'stop'));
  for (const item of h.waiting_items || []) {
    el.append(line('p', `${shortRef(item.ref, repo.repo)} Waiting for ${item.for.map((ref) => shortRef(ref, repo.repo)).join(', ')}`, 'muted'));
  }
  if (repo.enabled) {
    const cars = repo.platform;
    el.append(line('p', `Cars: ${cars.ready.length} ready, ${cars.parked.length} parked`));
    el.append(line('p', repo.train ? `Train ${repo.train.id} is at ${repo.train.phase}` : 'No train out'));
  }
  const to = repo.destination;
  if (to) el.append(line('p', `${to.host || 'live site'}: ${to.commit ? to.commit.slice(0, 7) : 'commit unknown'}`, 'muted'));
  return el;
}

function eventRow(event) {
  const when = new Date(event.time);
  const time = Number.isNaN(when.getTime()) ? '' : `${when.toLocaleString()}  `;
  return line('li', `${time}${event.kind || 'event'}  ${event.repo || ''}  ${event.text || ''}`);
}

function ago(seconds) {
  const s = Math.max(0, Math.round(seconds));
  return s < 120 ? `${s} s ago` : `${Math.round(s / 60)} min ago`;
}

function showFreshness() {
  const el = $('fresh');
  if (!last) {
    if (problem) el.textContent = problem;
    el.classList.toggle('stale', problem !== '');
    return;
  }
  const { snap, at } = last;
  const parts = [`Updated ${ago(snap.age_seconds + (Date.now() - at) / 1000)}`];
  const read = snap.board && Date.parse(snap.board.read_at);
  if (read) parts.push(`board read ${ago((Date.now() - read) / 1000)}`);
  const why = problem || snap.error || (snap.board && snap.board.error) || '';
  el.textContent = parts.join(', ') + (why ? `. ${why}` : '');
  el.classList.toggle('stale', why !== '');
}

async function refreshSnapshot() {
  const snap = await getJSON('/snapshot.json');
  last = { snap, at: Date.now() };
  $('repos').replaceChildren(...snap.repos.map(repoCard));
}

async function refreshEvents() {
  const got = await getJSON(cursor === null ? '/events.json' : `/events.json?since=${cursor}`);
  cursor = got.end;
  if (got.reset) events = [];
  events = [...got.events.reverse(), ...events].slice(0, EVENTS_SHOWN);
  $('events').replaceChildren(...events.map(eventRow));
}

let busy = false;
async function refresh() {
  if (busy || document.hidden) return;
  busy = true;
  const results = await Promise.allSettled([refreshSnapshot(), refreshEvents()]);
  const failed = results.find((r) => r.status === 'rejected');
  problem = failed ? String(failed.reason.message || failed.reason) : '';
  busy = false;
  showFreshness();
}

document.addEventListener('visibilitychange', refresh);
setInterval(refresh, REFRESH_MS);
setInterval(showFreshness, 1000);
refresh();
