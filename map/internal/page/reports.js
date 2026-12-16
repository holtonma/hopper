// Draws a slowdown report. report.js has its words, and dom.js what it shares with the map. Every period
// and repo is an address of its own, reached by plain links, so Back and bookmarks work by themselves.
'use strict';

const LISTED = 10; // items or trains of a cause, before the others are behind one more tap
const ISSUE_REPOS = 3; // with all repos shown, how many of a cause's repos get a button
const BAR = 100; // a bar's full width
// Longer than a report under way and then this one: each is at most 5 minutes (eventsLimit in hopper.go)
// and 2 s to stop it. Only building hopper takes that long. Once a build succeeds, the reports after it are
// quick, so a longer queue normally fits too.
const REPORT_LIMIT_MS = 660000;

const github = $('source').origin;
const view = viewOf(location.search, Date.now());
const forIssues = new Map(); // each repo's own report with its issues, asked for once

const p = (words, classes) => h('p', { class: classes || '' }, words);
const button = (words, act) => {
  const el = h('button', { type: 'button' }, words);
  el.addEventListener('click', act);
  return el;
};

// owner/repo#12 as a link; anything else, like a session, as it is. GitHub sends an issue's address on
// to the PR when the number is one's.
function item(ref) {
  const found = /^([A-Za-z0-9][A-Za-z0-9_-]*\/[A-Za-z0-9._-]+)#(\d+)$/.exec(ref);
  return found ? link(h, `${github}/${found[1]}/issues/${found[2]}`, ref) : ref;
}

function drawSteps(repos) {
  const now = Date.now();
  const step = (to, words) => (to ? h('a', { href: to }, words) : h('span', { class: 'muted' }, words));
  const choice = (to, words, chosen) => h('a', { href: to, ...(chosen ? { 'aria-current': 'true' } : {}) }, words);
  const row = (name, ...links) => h('div', { role: 'group', 'aria-label': name }, ...links);
  const named = view.repo && !repos.includes(view.repo.toLowerCase()) ? [...repos, view.repo] : repos;
  $('steps').replaceChildren(
    row('Period', step(earlierView(view), '← Previous'), step(laterView(view), 'Next →')),
    row('Length', choice(switched(view, 'week', now), 'Week', view.by === 'week'), choice(switched(view, 'day', now), 'Day', view.by === 'day')),
    row('Repo', choice(addressOf(view, { repo: '' }), 'All repos', !view.repo),
      named.map((repo) => choice(addressOf(view, { repo }), repo, repo.toLowerCase() === view.repo.toLowerCase()))),
  );
}

function drawBiggest(report) {
  if (report.biggest.length === 0) return null;
  return h('section', { 'aria-labelledby': 'biggest-title' }, h('h2', { id: 'biggest-title' }, 'The biggest'),
    h('ol', { id: 'biggest' }, report.biggest.map((name) => {
      const { text, tone } = compared(report, name, view);
      const to = h('a', { href: `#cause-${name}` }, causeTitle(name));
      to.addEventListener('click', () => { $(`cause-${name}`).open = true; });
      return h('li', {}, h('h3', {}, to), p(hoursWords(report.causes.find((c) => c.cause === name).item_hours), 'big'), p(text, tone));
    })));
}

// The first few of a list, and the rest behind a tap.
function listed(all, draw) {
  const rest = all.slice(LISTED);
  return [h('ul', {}, all.slice(0, LISTED).map(draw)),
    rest.length > 0 ? h('details', {}, h('summary', {}, `${rest.length} more`), h('ul', {}, rest.map(draw))) : null];
}

const ownReport = (repo) => {
  if (!forIssues.has(repo)) forIssues.set(repo, getJSON(dataAddress(view, repo, true), REPORT_LIMIT_MS));
  return forIssues.get(repo);
};

// The way from a cause to an issue in one repo: to the open one that was made before, or to a new one.
async function offerIssue(box, name, repo) {
  box.replaceChildren(p(`${repo}: looking for an earlier issue…`, 'muted'));
  try {
    const report = await ownReport(repo);
    if (report.version !== REPORT_VERSION) throw new Error('hopper was updated since the map started; start it again and reload this page');
    const before = report.issues.open.find((one) => one.cause === name);
    if (before) {
      box.replaceChildren(h('p', {}, 'Already an issue: ', link(h, before.url, `${repo}#${before.number}`)));
      return;
    }
    const to = link(h, issueAddress(report, name, view, github), `Create issue in ${repo}`);
    to.setAttribute('class', 'button');
    box.replaceChildren(to, ...(report.issues.error ? [p(`Couldn't check for an earlier issue: ${report.issues.error}`, 'wait')] : []));
  } catch (err) {
    forIssues.delete(repo);
    box.replaceChildren(p(`Couldn't make an issue for ${repo}: ${err.message || err}`, 'wait'), button('Try again', () => offerIssue(box, name, repo)));
  }
}

function drawCause(cause) {
  const name = cause.cause;
  const hours = (n) => `: ${hoursWords(n)}`;
  const issues = h('div', { class: 'issues' });
  const waited = cause.items.filter((it) => it.item_hours > 0);
  const open = cause.items.filter((it) => it.open);
  const part = (title, list) => (list ? h('div', {}, h('h3', {}, title), list) : null);
  const el = h('details', { id: `cause-${name}` },
    h('summary', {}, h('span', {}, causeTitle(name)), ' ', h('span', { class: 'mono' }, `${hoursWords(cause.item_hours)}, ${timesWords(cause.times)}`)),
    Object.hasOwn(CAUSES, name) ? p(CAUSES[name][1], 'muted') : null,
    p(`On the clock, however many waited${hours(cause.clock_hours)}`),
    part('Why', cause.reasons.length > 0 ? h('ul', {}, cause.reasons.map((r) => h('li', {}, `${r.reason}${hours(r.item_hours)}, ${timesWords(r.times)}`))) : null),
    part('What waited', waited.length > 0 ? listed(waited, (it) => h('li', {}, item(it.item), hours(it.item_hours))) : null),
    part('Trains', cause.trains.length > 0 ? listed(cause.trains, (t) => h('li', {}, t.pr ? link(h, `${github}/${t.pr.replace('#', '/pull/')}`, t.train) : t.train,
      ` ${t.repo}${hours(t.item_hours)}`)) : null),
    part('Still open, so not in the hours', open.length > 0 ? listed(open, (it) => h('li', {}, item(it.item))) : null),
    issues);
  if (cause.item_hours > 0) {
    const repos = view.repo ? [view.repo] : cause.repos.filter((r) => r.item_hours > 0).slice(0, ISSUE_REPOS).map((r) => r.repo);
    let offered = false;
    el.addEventListener('toggle', () => {
      if (!el.open || offered) return;
      offered = true;
      issues.replaceChildren(...repos.map((repo) => {
        const box = h('div', {});
        offerIssue(box, name, repo);
        return box;
      }));
    });
  }
  return el;
}

function bar(value, most) {
  const width = most > 0 ? (BAR * value) / most : 0;
  return s('svg', { class: 'bar', viewBox: `0 0 ${BAR} 8`, preserveAspectRatio: 'none', 'aria-hidden': 'true' }, s('rect', { width, height: 8 }));
}

function drawTrend(report) {
  const rows = report.periods.map((one) => ({ start: Date.parse(one.from), ...trendRow(one, view.by) }));
  const most = (key) => Math.max(0, ...rows.map((row) => row[key] || 0));
  const [hours, rate] = [most('hours'), most('rate')];
  const cell = (value, top, words) => (value === null ? h('td', { class: 'muted' }, '–') : h('td', {}, h('span', { class: 'mono' }, words), bar(value, top)));
  return h('section', { 'aria-labelledby': 'trend-title' }, h('h2', { id: 'trend-title' }, `The last ${rows.length} ${view.by}s`),
    h('table', { id: 'trend' },
      h('thead', {}, h('tr', {}, h('th', {}, view.by === 'day' ? 'Day' : 'Week from'), h('th', {}, 'Item-hours lost'), h('th', {}, 'Collisions per review'))),
      h('tbody', {}, rows.slice().reverse().map((row) => h('tr', {},
        h('td', {}, h('a', { href: addressOf(view, { start: row.start }), ...(row.start === view.start ? { 'aria-current': 'true' } : {}) }, dateWords(row.start, false)),
          row.note ? p(row.note, 'muted') : null),
        cell(row.hours, hours, row.hours === null ? '' : row.hours.toFixed(1)), cell(row.rate, rate, row.rate === null ? '' : row.rate.toFixed(2)))))),
    p('A collision is a car sent back for a conflict with the default branch, for each time an item went In review.', 'muted'));
}

function draw(report) {
  drawSteps(report.repos);
  $('note').textContent = `${isPartial(report) ? `This ${view.by} isn't over: it is compared with the same part of the ${view.by} before. ` : ''}Days are in UTC. Five items that wait one hour are five item-hours.`;
  const waited = report.causes.some((c) => c.item_hours > 0); // not `open`: a PR merged by hand leaves a wait open for ever
  const nothing = p(`Nothing recorded ${isPartial(report) ? 'yet ' : ''}in this ${view.by}${waited ? ', but waits from before went on' : ''}.`);
  $('report').replaceChildren(...[
    report.events === 0 ? nothing : null,
    ...(report.events > 0 || waited ? [drawBiggest(report),
      h('section', { 'aria-labelledby': 'causes-title' }, h('h2', { id: 'causes-title' }, 'Every cause'), h('div', { id: 'causes' }, report.causes.map(drawCause)))] : []),
    drawTrend(report),
  ].filter((el) => el !== null));
  // An address can name a cause too, since the links under "The biggest" do.
  const named = report.causes.find((c) => `#cause-${c.cause}` === location.hash);
  const el = named && $(`cause-${named.cause}`);
  if (el) {
    el.open = true;
    el.scrollIntoView();
  }
}

async function load() {
  $('report').replaceChildren(p('Loading…'));
  try {
    const report = await getJSON(dataAddress(view, view.repo, false), REPORT_LIMIT_MS);
    if (report.version !== REPORT_VERSION) throw new Error('hopper was updated since the map started; start it again and reload this page');
    draw(report);
  } catch (err) {
    $('report').replaceChildren(p(`Couldn't read the report: ${err.message || err}`, 'wait'), button('Try again', load));
  }
}

$('period').textContent = `${periodWords(view)} · ${view.repo || 'all repos'}`;
if (view.problem) {
  $('period').textContent = view.problem;
  $('report').replaceChildren(h('a', { href: addressOf(view) }, `Go to this ${view.by}`));
} else {
  drawSteps([]);
  load();
}
