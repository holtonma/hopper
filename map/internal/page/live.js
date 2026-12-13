// When to read what: the events log through the live stream, the snapshot once a minute and after
// events. The clock, the timers, fetch and EventSource come in as arguments, so that
// test/unit/map_page.bats can run this file, after layout.js, in Node.
'use strict';

const POLL_MS = 60000;
const FIRST_RETRY_MS = 5000; // for the first events, without which there is no stream
const AFTER_EVENT_MS = 1000; // one refetch for all the events of a second
const BATCH_MS = 50;
const SILENT_MS = 35000; // two of the server's heartbeats, and some room
const REOPEN_MS = 5000; // doubled after each try that fails, up to POLL_MS

// Follows the events log: through the stream while it works, and by asking once a minute while it
// doesn't. `connect` makes an EventSource and `getJSON` fetches. `onEvents` gets the new events,
// oldest first, and {first, reset}; `onBack` is called when a lost stream works again. The stream
// is closed while the page is hidden: a browser opens only 6 connections to one server, so the
// streams of background tabs would block the next tab.
function followLog({ connect, getJSON, now, later, onEvents, onBack }) {
  let cursor = null; // the log's line we have read to
  let shown = false;
  let source = null;
  let live = false;
  let down = false;
  let heard = 0; // when the stream last said something, or was opened
  let reopenAt = 0;
  let delay = REOPEN_MS;
  let asking = false;
  let asked = -Infinity; // when we last polled
  let problem = '';
  let batch = null;

  const add = (events, reset) => {
    if (!batch) {
      batch = { events: [], reset: false };
      later(() => {
        const { events: all, reset: again } = batch;
        batch = null;
        onEvents(all, { first: false, reset: again });
      }, BATCH_MS);
    }
    if (reset) batch = Object.assign(batch, { events: [], reset: true });
    batch.events.push(...events);
  };

  const close = () => {
    if (source) source.close();
    source = null;
    live = false;
  };

  const fail = () => {
    close();
    down = true;
    reopenAt = now() + delay;
    delay = Math.min(POLL_MS, delay * 2);
  };

  // The browser would connect again by itself, but not after every failure, so we always do it.
  const open = () => {
    close();
    const mine = connect(`/events?since=${cursor}`);
    source = mine;
    heard = now();
    const on = (name, act) => mine.addEventListener(name, (message) => {
      if (source !== mine) return;
      heard = now();
      act(message);
    });
    on('open', () => {
      const back = down;
      live = true;
      down = false;
      delay = REOPEN_MS;
      problem = '';
      if (back) onBack();
    });
    on('heartbeat', () => {});
    on('reset', () => {
      cursor = 0;
      add([], true);
    });
    on('event', (message) => {
      const line = Number(message.lastEventId);
      if (line <= cursor) return;
      cursor = line;
      add([JSON.parse(message.data)], false);
    });
    on('error', fail);
  };

  const poll = async () => {
    if (asking) return;
    asking = true;
    asked = now();
    const from = cursor;
    try {
      const got = await getJSON(from === null ? '/events.json' : `/events.json?since=${from}`);
      problem = '';
      if (cursor === from) { // else the stream was faster
        cursor = got.end;
        if (from === null || got.reset || got.events.length > 0) onEvents(got.events, { first: from === null, reset: got.reset });
        if (shown && (from === null || got.reset)) open();
      }
    } catch (err) {
      if (!live) problem = String(err.message || err); // else the stream came back, and no poll would clear it
    }
    asking = false;
  };

  return {
    show() {
      if (shown) return;
      shown = true;
      if (cursor === null) poll();
      else open();
    },
    hide() {
      shown = false;
      close();
      down = false;
      delay = REOPEN_MS;
    },
    // Call this about once a second.
    tick() {
      if (!shown) return;
      if (source && now() - heard > SILENT_MS) fail();
      if (down && !source && now() >= reopenAt) open();
      if (cursor === null ? now() - asked >= FIRST_RETRY_MS : down && now() - asked >= POLL_MS) poll();
    },
    state: () => ({ live, down, problem }),
  };
}

// Reads the snapshot once a minute and soon after events, one at a time, and never while hidden.
// `after` is called when a read has ended, well or not, and `state` says which.
function refresher({ read, now, later, after = () => {} }) {
  let shown = false;
  let busy = false;
  let again = false;
  let planned = false;
  let started = -Infinity;
  let problem = '';

  const turn = async () => {
    if (!shown) return;
    if (busy) {
      again = true;
      return;
    }
    busy = true;
    started = now();
    try {
      await read();
      problem = '';
    } catch (err) {
      problem = String(err.message || err);
    }
    busy = false;
    after();
    if (again) soon();
    again = false;
  };

  function soon() {
    if (planned) return;
    planned = true;
    later(() => {
      planned = false;
      turn();
    }, AFTER_EVENT_MS);
  }

  return {
    soon,
    show() {
      if (shown) return;
      shown = true;
      turn();
    },
    hide() {
      shown = false;
    },
    tick() {
      if (shown && !busy && now() - started >= POLL_MS) turn();
    },
    state: () => ({ problem }),
  };
}

// What the page shows: the last snapshot, and what events changed since. `asked` is called when a
// snapshot is asked for, and `got` with the snapshot: it returns what to draw, or null when the page
// already shows that. `moved` returns the repos after these events.
function pageRepos() {
  let drawn = ''; // the last snapshot drawn, as JSON; empty when an event changed the page since
  let made = null; // when the last snapshot was made
  let late = []; // events that came after the snapshot under way was asked for, so it may not know them
  return {
    asked() {
      late = [];
    },
    got(snapshot, day) {
      made = snapshot.generated_at;
      const repos = late.filter((event) => isNews(event, made)).reduce(applyEvent, snapshot.repos);
      const now = day + JSON.stringify(repos);
      if (now === drawn) return null;
      drawn = now;
      return repos;
    },
    moved(repos, events, now) {
      const recent = events.filter((event) => isRecent(event, now) && isNews(event, made));
      late.push(...recent);
      const after = recent.reduce(applyEvent, repos);
      if (after !== repos) drawn = '';
      return after;
    },
  };
}
