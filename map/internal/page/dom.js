// What the map and the reports page both use to build their elements and to read from the server.
'use strict';

// Longer than the server can take for a snapshot: a refresh under way, 2 seconds, and one refresh more. A refresh is
// at most 60 s for hopper, 2 s to stop it and 5 s for the live commits. Building hopper first, after an update, can
// take longer: the page then says so, and asks again. Reports can take longer too (reports.js).
const FETCH_LIMIT_MS = 150000;
const $ = (id) => document.getElementById(id);
const svg = document.querySelector('svg'); // each page has one, which also says what namespace SVG has

// ---- Elements. Text from the board or the events log only ever becomes textContent. ----

function build(el, attrs, children) {
  for (const [name, value] of Object.entries(attrs || {})) el.setAttribute(name, value);
  el.append(...children.flat().filter((c) => c !== null && c !== undefined));
  return el;
}
const h = (tag, attrs, ...children) => build(document.createElement(tag), attrs, children);
const s = (tag, attrs, ...children) => build(document.createElementNS(svg.namespaceURI, tag), attrs, children);

// A link to GitHub, or just its content when the address is anything else.
function link(make, url, ...children) {
  const to = URL.canParse(url) ? new URL(url) : null;
  if (!to || to.protocol !== 'https:' || to.host !== 'github.com') return make === s ? s('g', {}, ...children) : h('span', {}, ...children);
  return make('a', { href: to.href, target: '_blank', rel: 'noopener noreferrer' }, ...children);
}

async function getJSON(url, limit = FETCH_LIMIT_MS) {
  const res = await fetch(url, { signal: AbortSignal.timeout(limit) });
  if (res.status === 401) { // on the local network, after 90 days or hopper map --new-token; the answer is a page
    throw new Error(`this device is no longer let in; open the link that hopper map --link --port ${location.port || 80} prints`);
  }
  const body = await res.json();
  if (!res.ok) throw new Error(body.error || `the server answered ${res.status}`);
  return body;
}
