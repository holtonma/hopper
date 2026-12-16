// Just enough of a browser to run the map's pages in Node (test/unit/map_page.bats and reports_page.bats):
// elements that keep their children, a clock that `pass` moves, and a server whose answers the test gives
// by hand with `reply`.
const assert = require('node:assert');
const start = Date.parse('2026-12-12T15:00:00Z');
let time = start;
Date.now = () => time;
class El {
  constructor(tag) { Object.assign(this, { tag, parent: null, children: [], attrs: {}, text: '', heard: {}, hidden: false, style: {}, classList: { toggle() {} }, origin: 'https://github.com' }); }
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
    const [, x, y] = /translate\((\S+) (\S+)\)/.exec(this.attrs.transform || '') || [0, 100, 100];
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
AbortSignal.timeout = (ms) => ({ ms });
globalThis.fetch = (url, { signal }) => new Promise((done) => { asked.push({ url, done, limit: signal.ms }); });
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
