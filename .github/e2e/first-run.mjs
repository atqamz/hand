import fs from 'node:fs';
import path from 'node:path';
import { fixture } from './fixture.mjs';
import { Box, candidate, check, Client, commit, distDir, equal, exe, fails, irohVersion, lacks, luvusTested, matches, ok, phase, schema, serve, startBoard, stopAll, textOf, toon, version, win } from './lib.mjs';

const missing = (h) => `${h} not found on PATH`;

async function cli(box, srv) {
  const v = toon((await ok(await box.hand(['version']), 'hand version')).out).fields;
  equal([v.version, v.channel, v.commit, v.schema, v.luvus, v.iroh], [version, 'stable', commit(), String(schema), luvusTested, irohVersion], 'hand version reports the candidate build');

  const made = await fixture(box);
  const init = toon(made.init.out).fields;
  matches(init.id, /^[0-9a-f]{13}$/, 'hand init prints a fleet id');
  equal(init.created, 'true', 'hand init created the fleet');
  matches(init.luvus, new RegExp(`pinned`), 'hand init pinned a Luvus');
  matches(init.luvus, new RegExp(luvusTested.replace(/\./g, '\\.')), 'the pinned Luvus is the tested version');
  for (const f of ['hand.db', 'AGENTS.md', 'routing.json', path.join('memory', 'operator.md')]) check(fs.existsSync(path.join(box.fleet, f)), `hand init wrote ${f}`);
  const again = toon((await ok(await box.hand(['init']), 'a second hand init')).out).fields;
  equal([again.created, again.id], ['false', init.id], 'a second hand init finds the same fleet');

  const fleets = toon((await ok(await box.hand(['fleet', 'list']), 'hand fleet list')).out).tables.fleets;
  equal(fleets.map((f) => [f.id, f.name, f.state]), [[init.id, 'fleet', 'ok']], 'the fleet is registered and found');

  const projects = toon((await ok(await box.hand(['project', 'list']), 'hand project list')).out).tables.projects;
  equal(projects.map((p) => p.name ?? p.project), ['alpha', 'beta'], 'both projects are listed');
  const tasks = toon((await ok(await box.hand(['task', 'list', '--status', 'all']), 'hand task list')).out).tables.tasks;
  equal(tasks.map((t) => [t.id, t.title]).sort(), [['t1', 'Fix the login redirect'], ['t2', 'Add a CSV export'], ['t3', 'Update the README']], 'the three tasks are listed');
  await ok(await box.hand(['task', 'add', '--parent', 't1', 'alpha', 'Fix the login redirect on Safari']), 'hand task add --parent t1');
  const nested = toon((await ok(await box.hand(['task', 'list', '--status', 'all']), 'hand task list after nesting')).out).tables.tasks;
  equal(nested.map((t) => [t.id, t.parent]), [['t1', ''], ['t4', 't1'], ['t2', ''], ['t3', '']], 'hand task list puts a child under its parent');
  const flat = toon((await ok(await box.hand(['task', 'list', '--flat', '--status', 'all']), 'hand task list --flat')).out).tables.tasks;
  check(flat.every((t) => t.parent === undefined), 'hand task list --flat has no parent column');
  const shownParent = toon((await ok(await box.hand(['task', 'show', 't1']), 'hand task show t1')).out);
  equal([shownParent.fields.parent, shownParent.tables.children.map((c) => c.id)], ['none', ['t4']], 'hand task show lists the children');
  equal(toon((await ok(await box.hand(['task', 'show', 't4']), 'hand task show t4')).out).fields.parent, 't1', 'hand task show names the parent');

  const orient = await ok(await box.hand(['orient']), 'hand orient');
  check(Buffer.byteLength(orient.out) < 6000, `hand orient stays under its byte budget (${Buffer.byteLength(orient.out)} bytes)`);
  matches(orient.out, /^tasks: inbox=3 active=1 done=0 abandoned=0$/m, 'hand orient counts the tasks');
  matches(orient.out, /^fleet: fleet \(/m, 'hand orient names the fleet');

  const track = toon((await ok(await box.hand(['attempt', 'track']), 'hand attempt track exits 0 with no attempt')).out).tables.track;
  equal(track, [], 'hand attempt track prints an empty track table');
  equal(fs.readFileSync(path.join(box.fleet, 'routing.json'), 'utf8'), '{}\n', 'hand init wrote an empty routing.json');

  const models = toon((await ok(await box.hand(['models']), 'hand models exits 0 with no harness installed')).out);
  equal(models.tables.listings.map((l) => [l.harness, l.state]), ['claude', 'codex', 'opencode', 'agy', 'copilot', 'omp'].map((h) => [h, missing(h)]), 'hand models gives each harness a reason, not an error');
  check(models.tables.models.some((m) => m.harness === 'claude' && m.source === 'built-in'), 'hand models lists the built-in Claude models');
  check(!models.tables.models.some((m) => m.source === 'discovered'), 'hand models discovers no model without a harness');

  const doctor = await box.hand(['doctor']);
  await ok(doctor, 'hand doctor exits 0 with no harness installed and an empty routing.json');
  const checks = toon(doctor.out).tables.checks;
  const state = (name) => checks.find((c) => c.check === name)?.state;
  for (const name of ['luvus pin', 'hand.version', 'schema', 'fleet', 'routing.json', 'memory', 'project alpha', 'project beta']) equal(state(name), 'ok', `hand doctor: ${name} is ok`);
  if (!win) check(['ok', 'warn'].includes(state('modes')), 'hand doctor: the mode check reports a state');
  equal(state('visual c++ runtime'), win ? 'ok' : undefined, `hand doctor: the Visual C++ runtime row ${win ? 'is ok' : 'is Windows only'}`);
  const git = checks.find((c) => c.check === 'git');
  equal([git.state, git.fix], win ? ['warn', 'core.longpaths is off; run `git config --global core.longpaths true`'] : ['ok', ''], `hand doctor: git is ${win ? 'a warning for core.longpaths on Windows' : 'ok'}`);
  equal(checks.filter((c) => c.state === 'fail'), [], 'hand doctor: no check fails');
  equal(checks.find((c) => c.check === 'harness')?.state, 'warn', 'hand doctor: the harness row warns that none is installed');
  check(checks.every((c) => !/^harness /.test(c.check) || c.state !== 'fail'), 'hand doctor: no harness row fails');
  equal(toon(doctor.out).fields.server, 'not running', 'hand doctor: the Luvus server is not running yet');
  equal(state('iroh'), 'info', 'hand doctor: iroh is information only while the Board runs without --iroh');
  matches(toon(doctor.out).fields.iroh ?? '', new RegExp(`^${irohVersion.replace(/\./g, '\\.')} `), 'hand doctor: the installed sidecar and its version are listed');
  equal(state('skills'), 'ok', 'hand doctor: skills is ok with no managed skill');
  equal(state('mcp sets'), 'info', 'hand doctor: mcp sets is information only while the fleet has no set');
  equal(state('mcp secrets'), undefined, 'hand doctor: there is no mcp secrets row without a set');
  check(['ok', 'info'].includes(state('desktop')), 'hand doctor: the desktop row is ok or information only');
  return made;
}

async function board(box, srv, made) {
  const link = await startBoard(box);
  const id = toon(made.init.out).fields.id;
  const origin = link.origin;
  equal(link.pathname, `/${id}/`, 'the login link points at the fleet page');
  equal(toon((await box.hand(['open', '--print'])).out).fields.link, `handboard://view/${id}/`, 'hand open --print prints the Desktop link, which holds no token');
  matches(link.searchParams.get('token') ?? '', /^[0-9a-f]{48}$/, 'the login link carries the fleet token');
  const addr = box.read('board.addr').trim();
  equal(`http://${addr}`, origin, 'board.addr names the address the link uses');

  const host = new Client(origin);
  const anon = await host.get(`/${id}/`);
  equal(anon.status, 403, 'the fleet page refuses a request without the token');
  check(!anon.text.includes('Fix the login redirect'), 'the refusal shows nothing of the fleet');
  const wrong = await host.get(`/${id}/?token=${'0'.repeat(48)}`);
  equal(wrong.status, 403, 'a wrong token is refused');
  const login = await host.get(`${link.pathname}${link.search}`);
  equal([login.status, login.location], [303, `/${id}/`], 'the login link redirects to the fleet page');
  check(login.cookies.some((c) => c.startsWith(`hand_board_${id}=`) && /HttpOnly/i.test(c) && /SameSite=Strict/i.test(c)), 'the login sets an HttpOnly, SameSite=Strict cookie');
  check(!link.searchParams.has('keep'), 'the printed login link does not ask to be kept');
  check(login.cookies.every((c) => !/Max-Age/i.test(c)), 'a login without keep=1 is a session cookie');
  const kept = await host.get(`${link.pathname}${link.search}&keep=1`);
  equal([kept.status, kept.location], [303, `/${id}/`], 'the keep=1 login link redirects to the fleet page');
  check(kept.cookies.some((c) => c.startsWith(`hand_board_${id}=`) && /Max-Age=34560000/i.test(c)), 'a keep=1 login on loopback lasts 400 days');

  const page = await host.get(`/${id}/`);
  equal(page.status, 200, 'the fleet page answers 200 with the cookie');
  for (const region of ['status', 'console', 'timeline', 'queue', 'tasks']) matches(page.text, new RegExp(`data-region="${region}"`), `the fleet page has the ${region} region`);
  matches(textOf(page.text), /Fix the login redirect/, 'the fleet page lists a task');
  matches(page.headers.get('content-security-policy') ?? '', /default-src 'none'; script-src 'self'; style-src 'self'/, 'the page carries the strict CSP');
  lacks(page.text, /rel="manifest"|data-worker/, 'a loopback page offers no install manifest');
  const screen = await host.get(`/${id}/supervisor`);
  equal(screen.status, 200, 'the Screen page answers 200');
  matches(screen.text, /data-region="sup"/, 'the Screen page has the sup region');
  matches(screen.text, /data-region="status"/, 'the Screen page has the live status region');
  matches(screen.text, /data-icon-working=/, 'the Screen page can change the favicon');
  matches(screen.text, /href="\/[^"]+\/supervisor"/, 'the rail links the Screen page');
  equal((await host.get('/')).status, 200, 'the fleet list answers on loopback');
  matches((await host.get('/')).text, new RegExp(`href="/${id}/"`), 'the fleet list links the fleet');

  const api = await host.get(`/${id}/api/v1/status`);
  equal(api.status, 200, '/api/v1/status answers with the board session');
  matches(api.headers.get('content-type') ?? '', /application\/json/, '/api/v1 returns JSON');
  const envelope = JSON.parse(api.text);
  equal([envelope.version, envelope.fleet.id], [1, id], 'the API envelope names v1 and the fleet');
  check(Boolean(envelope.cursor) && envelope.cursor === api.headers.get('x-hand-cursor'), 'the API response carries the same cursor header');
  equal((await host.get(`/${id}/api/v1/status?since=${encodeURIComponent(envelope.cursor)}`)).status, 304, 'the same cursor is not modified');
  equal((await new Client(origin).get(`/${id}/api/v1/status`)).status, 401, '/api/v1 refuses a request without a session');
  const mcp = await host.get(`/${id}/api/v1/mcp`);
  equal(mcp.status, 200, '/api/v1/mcp answers with the board session');
  equal(typeof JSON.parse(mcp.text).data.default, 'string', '/api/v1/mcp holds the fleet default as a string');
  equal([JSON.parse(mcp.text).data.sets, JSON.parse(mcp.text).data.findings], [[], []], '/api/v1/mcp lists no set and no finding in a fresh fleet');
  equal(JSON.parse(mcp.text).data.services, [], '/api/v1/mcp lists no shared service in a fresh fleet');
  const planted = ['gh', 'p_', 'E2E'.repeat(12)].join('');
  fs.mkdirSync(path.join(box.fleet, 'mcp'), { recursive: true });
  fs.writeFileSync(path.join(box.fleet, 'mcp', 'web.json'), JSON.stringify({ mcpServers: { s: { command: 'npx', env: { API_TOKEN: planted } } } }));
  fs.writeFileSync(path.join(box.fleet, 'mcp', 'bad.json'), `{"mcpServers": {"s": "${planted}"`);
  const sets = await host.get(`/${id}/api/v1/mcp`);
  const setsData = JSON.parse(sets.text).data;
  equal(setsData.sets.map((s) => [s.name, s.state, s.servers.map((v) => v.name)]), [['bad', 'invalid', []], ['web', 'ok', ['s']]], '/api/v1/mcp lists each set with its state and server names');
  equal(setsData.findings, [{ path: 'web.s.env.API_TOKEN' }], '/api/v1/mcp names the path of a literal secret');
  check(!sets.text.includes(planted) && !sets.text.includes('npx'), '/api/v1/mcp holds no value of a set file');
  const mcpList = await ok(await box.hand(['mcp', 'list']), 'hand mcp list');
  check(!mcpList.out.includes(planted) && toon(mcpList.out).tables.sets.length === 2, 'hand mcp list shows both sets and no value');
  fs.rmSync(path.join(box.fleet, 'mcp'), { recursive: true, force: true });
  equal((await new Client(origin).get(`/${id}/api/v1/mcp`)).status, 401, '/api/v1/mcp refuses a request without a session');

  const events = await host.get(`/${id}/events?page=supervisor`, { stream: true, timeout: 40_000 });
  equal(events.status, 200, '/events answers 200');
  matches(events.headers.get('content-type') ?? '', /text\/event-stream/, '/events streams');
  const reader = events.res.body.getReader();
  let seen = '';
  const deadline = Date.now() + 30_000;
  while (Date.now() < deadline && !seen.includes('event: beat')) {
    const { value, done } = await reader.read();
    if (done) break;
    seen += Buffer.from(value).toString();
  }
  await reader.cancel();
  matches(seen, /event: status/, '/events sends the status first');
  matches(seen, /event: sup/, '/events sends the sup region');
  matches(seen, /event: beat/, '/events sends a heartbeat when nothing else changed');
  equal((await new Client(origin).get(`/${id}/events`)).status, 403, '/events refuses a request without a session');

  const doc = await host.get(`/${id}/doc/docs/export-notes.md`);
  equal(doc.status, 200, 'the document viewer serves a file inside the fleet folder');
  matches(doc.text, /<h[1-6][^>]*>Export notes<\/h[1-6]>/, 'the viewer renders the Markdown');
  matches((await host.get(`/${id}/doc/docs/export-notes.md?raw`)).text, /^# Export notes/, 'the raw file is served too');
  matches(textOf((await host.get(`/${id}/doc/docs/nested/log.txt`)).text), /line one/, 'the viewer shows a text file');
  const token = fs.readFileSync(path.join(box.fleet, 'board.token'), 'utf8').trim();
  for (const refused of ['hand.db', 'board.token', 'AGENTS.md', 'luvus/note.txt', 'locks/note.txt', 'projects/note.txt', 'backups/note.txt', 'cache/note.txt', '.claude']) {
    const res = await host.get(`/${id}/doc/${refused}`);
    check(res.status === 403 && /does not show Hand&#39;s own files/.test(res.text) && !res.text.includes('SQLite format') && !res.text.includes(token) && !res.text.includes('inside '), `the viewer refuses ${refused} with the reason`);
  }
  const climbed = await host.raw(`/${id}/doc/docs/../hand.db`);
  check(climbed.status !== 200 && !climbed.text.includes('SQLite format'), `the viewer does not serve hand.db through a .. segment (${climbed.status})`);
  const encoded = await host.raw(`/${id}/doc/docs/%2e%2e/hand.db`);
  check(encoded.status !== 200 && !encoded.text.includes('SQLite format'), `the viewer does not serve hand.db through an encoded .. segment (${encoded.status})`);
  equal((await new Client(origin).get(`/${id}/doc/docs/export-notes.md`)).status, 403, 'the viewer refuses a request without a session');

  equal(toon((await box.hand(['open', '--print', '--doc', 'docs/export-notes.md'])).out).fields.link, `handboard://view/${id}/doc/docs/export-notes.md`, 'hand open --print --doc links the Desktop document viewer');
  const docLink = new URL(`/${id}/doc/docs/export-notes.md?token=${link.searchParams.get('token')}`, origin);
  const docLogin = await new Client(origin).get(`${docLink.pathname}${docLink.search}`);
  equal([docLogin.status, docLogin.location], [303, `/${id}/doc/docs/export-notes.md`], 'the --doc login link lands on the document');
  for (const refused of ['../hand.db', '/etc/hosts', 'hand.db', 'luvus/note.txt', 'locks/note.txt', 'projects/note.txt', 'backups/note.txt', 'cache/note.txt', '.claude']) {
    await fails(await box.hand(['open', '--print', '--doc', refused]), `hand open --doc refuses ${refused}`, 2);
  }

  const funnel = await new Client(origin, { 'Tailscale-Funnel-Request': '?1' }).get(`/${id}/`);
  equal(funnel.status, 403, 'a Tailscale Funnel request is refused');
  matches(textOf(funnel.text), /does not answer the public internet/, 'the Funnel refusal says why');

  const connect = await host.get(`/${id}/connect`);
  equal(connect.status, 200, 'the host opens the Companion page');
  const csrf = connect.text.match(/name="csrf" value="([^"]+)"/)?.[1];
  check(Boolean(csrf), 'the Companion page carries a form token');
  const minted = await host.post(`/${id}/connect/code`, { csrf, base: origin });
  equal(minted.status, 200, 'the host mints a pairing code');
  const code = minted.text.match(/class="code-big"[^>]*>([A-Z0-9]{5}-[A-Z0-9]{5})</)?.[1];
  check(Boolean(code), `the page shows a pairing code (${code?.replace(/./g, '*')})`);
  matches(minted.text, new RegExp(`${origin.replace(/[.]/g, '\\.')}/${id}/pair#${code}`), 'the pairing link holds the code after the #');
  matches(minted.text, /<svg[^>]*QR code/, 'the page draws a QR code on its own');

  const proxy = { 'X-Forwarded-For': '100.64.0.2', 'X-Forwarded-Proto': 'https' };
  const phone = new Client(origin, proxy);
  const form = await phone.get(`/${id}/pair`);
  equal(form.status, 200, 'the Companion opens the pairing form');
  matches(form.text, /name="code"/, 'the form asks for the code');
  equal((await phone.get(`/${id}/`)).status, 403, 'an unpaired Companion is refused');
  const wrongCode = await phone.post(`/${id}/pair`, { code: 'AAAAA-AAAAA', name: 'E2E phone' });
  equal(wrongCode.status, 403, 'a wrong code is refused');
  const paired = await phone.post(`/${id}/pair`, { code: code.toLowerCase(), name: 'E2E phone' });
  equal([paired.status, paired.location], [303, `/${id}/`], 'the right code pairs the Companion and redirects to the fleet');
  check(paired.cookies.some((c) => c.startsWith(`__Host-hand_phone_${id}=`) && /HttpOnly/i.test(c) && /SameSite=Lax/i.test(c) && /Secure/i.test(c)), 'the Companion gets its own HttpOnly, Secure, SameSite=Lax cookie');
  check(!paired.cookies.some((c) => c.includes(fs.readFileSync(path.join(box.fleet, 'board.token'), 'utf8').trim())), 'the Companion never receives the fleet token');
  const reuse = await new Client(origin, proxy).post(`/${id}/pair`, { code, name: 'second phone' });
  equal(reuse.status, 403, 'the code works once');
  matches(textOf(reuse.text), /already used/, 'a spent code says so');

  const home = await phone.get(`/${id}/`);
  equal(home.status, 200, 'the paired Companion opens the fleet page');
  lacks(home.text, /rel="manifest"|data-worker/, 'behind the proxy headers the page offers no install manifest');
  const feed = await phone.get(`/${id}/alerts/feed?wait=0`);
  equal(feed.status, 200, 'the paired Companion reads the alert feed');
  matches(feed.headers.get('content-type') ?? '', /^application\/json/, 'the feed is JSON');
  check(feed.headers.get('content-length') === String(Buffer.byteLength(feed.text)), 'the feed has a Content-Length');
  const feedBody = JSON.parse(feed.text);
  equal([feedBody.version, feedBody.fleet.id, Array.isArray(feedBody.alerts), typeof feedBody.cursor], [1, id, true, 'number'], 'the feed names its version and fleet');
  const rail = await phone.get('/');
  equal(rail.status, 200, 'the paired Companion opens the fleet list');
  matches(rail.text, new RegExp(`href="/${id}/"`), 'the rail lists the fleet the Companion is paired with');
  equal(phone.cookie(`__Host-hand_phone_${id}`)?.length > 20, true, 'the Companion keeps its secret in the cookie');
  const strange = await new Client(origin, proxy).get('/');
  equal(strange.status, 200, 'a proxied request without a session gets the fleet list page');
  check(!strange.text.includes(id), 'it names no fleet');
  const mine = await phone.get(`/${id}/connect`);
  matches(textOf(mine.text), /This Companion/, 'the Companion page reads "This Companion" on the Companion');
  const nested = await phone.post(`/${id}/connect/code`, { csrf: mine.text.match(/name="csrf" value="([^"]+)"/)?.[1], base: origin });
  equal(nested.status, 403, 'a paired Companion cannot mint a code');

  for (const route of ['/manifest.webmanifest', '/offline']) {
    const first = await new Client(origin, proxy).get(route);
    const last = first.status === 307 ? await new Client(origin, proxy).get(first.location) : first;
    equal(last.status, 404, `${route} ends in 404`);
  }
  const worker = await new Client(origin, proxy).get('/sw.js');
  check(worker.status === 200 && /javascript/.test(worker.headers.get('content-type') ?? ''), '/sw.js answers 200 as JavaScript');
  matches(worker.text, /registration\.unregister\(\)/, 'the worker unregisters itself');
  lacks(worker.text, /"fetch"/, 'the worker has no fetch handler');

  const alerts = await host.get(`/${id}/alerts`);
  equal(alerts.status, 200, 'the host opens the Alerts page');
  matches(textOf(alerts.text), /Alerts The last 7 days/, 'the Alerts page says what it lists');
  const listed = await host.get(`/${id}/connect`);
  matches(textOf(listed.text), /E2E phone/, 'the host lists the paired Companion');
  const phoneId = listed.text.match(/action="[^"]*\/connect\/revoke"><input type="hidden" name="csrf" value="[^"]*"><input type="hidden" name="id" value="(\d+)"/)?.[1];
  check(Boolean(phoneId), 'the host offers Revoke for the Companion');
  const revoked = await host.post(`/${id}/connect/revoke`, { csrf: listed.text.match(/name="csrf" value="([^"]+)"/)[1], id: phoneId });
  equal(revoked.status, 303, 'the host revokes the Companion');
  const gone = await phone.get(`/${id}/`);
  equal(gone.status, 403, 'the revoked Companion is refused at once');
  matches(textOf(gone.text), /no longer paired/, 'the refusal says the Companion is no longer paired');
  check(!gone.text.includes('Fix the login redirect'), 'the refusal shows nothing of the fleet');
  equal((await phone.get(`/${id}/alerts/feed?wait=0`)).status, 403, 'the revoked Companion is refused the alert feed');
  equal((await host.get(`/${id}/`)).status, 200, 'the host stays signed in after the revoke');

  const doctor = toon((await box.hand(['doctor'])).out).tables.checks;
  equal(doctor.find((c) => c.check === 'board')?.state, 'ok', 'hand doctor: the board answers');

  const pid = box.read('board.pid');
  matches(pid ?? '', new RegExp(`^\\d+ \\S+ ${path.join(box.bin, `hand${exe}`).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*$`, 'm'), 'board.pid names the installed hand');
  equal(toon((await ok(await box.hand(['watch', 'stop']), 'hand watch stop')).out).fields.watcher, 'not running', 'no watcher runs without a supervisor');
  equal(toon((await ok(await box.hand(['board', 'stop']), 'hand board stop')).out).fields.board, 'stopped', 'hand board stop stops the board');
  check(box.read('board.pid') === null, 'board.pid is gone');
  const down = await fetch(`${origin}/`, { signal: AbortSignal.timeout(3000) }).then(() => 'answers', () => 'refused');
  equal(down, 'refused', 'the board no longer answers');
  equal(toon((await ok(await box.hand(['board', 'stop']), 'a second hand board stop')).out).fields.board, 'not running', 'a second stop says not running');
}

async function iroh(box, made) {
  const id = toon(made.init.out).fields.id;
  const stub = (name) => path.join(box.file('iroh'), name);
  const wait = async (what, ok) => {
    for (let i = 0; i < 300 && !ok(); i++) await new Promise((r) => setTimeout(r, 100));
    check(ok(), what);
  };
  fs.writeFileSync(box.file('board.iroh'), 'stopped\n');
  const link = await startBoard(box);
  await wait('a Board restarted with the recorded setting starts the sidecar', () => /^ready [0-9a-f]{64} https:\/\/relay\.example\.test\.\/$/m.test(box.read('board.iroh') ?? ''));
  const endpoint = 'ab'.repeat(32);
  const doctor = toon((await ok(await box.hand(['doctor']), 'hand doctor with the sidecar running')).out);
  equal(doctor.tables.checks.find((c) => c.check === 'iroh')?.state, 'ok', 'hand doctor: iroh is ok while the sidecar is ready');
  equal(doctor.fields.iroh_id, endpoint, 'hand doctor prints the endpoint ID');
  const host = new Client(link.origin);
  await host.get(`${link.pathname}${link.search}`);
  const connect = await host.get(`/${id}/connect`);
  matches(textOf(connect.text), new RegExp(`Companion access over iroh is online\\. The Companion can pair with this host\\. Endpoint ID ${endpoint}`), 'the Companion page shows the sidecar ready, with its endpoint ID');
  const csrf = connect.text.match(/name="csrf" value="([^"]+)"/)?.[1];
  const app = await host.post(`/${id}/connect/app`, { csrf });
  equal(app.status, 200, 'the host asks for a Hand app link');
  const appText = textOf(app.text);
  const appShown = appText.replace(/handboard:\/\/[^"<\s]+/g, 'handboard://…');
  matches(appText, new RegExp(`handboard://c#v=1&e=${endpoint}&f=${id}&c=[0-9A-Z]{10}&r=https%3A%2F%2Frelay\\.example\\.test\\.%2F`), 'the Hand app link is canonical, with this fleet and the relay', appShown);
  matches(app.text, /<svg class="qr"/, 'the Hand app link has a QR code', appShown);
  const args = fs.readFileSync(stub('stub.args'), 'utf8').split('\n');
  equal(args.slice(0, 6).filter((_, i) => i % 2 === 0), ['--board', '--secret-file', '--key-dir'], 'the sidecar was started with the board address, the secret file and the key folder');
  equal([path.basename(args[3]), path.basename(args[5]), path.dirname(args[3]) === path.dirname(args[5])], ['board.peer', 'iroh', true], 'the secret file and the key folder sit together in the Hand home');
  matches(args[1], /^127\.0\.0\.1:[0-9]+$/, 'the sidecar is pointed at a loopback peer listener');
  const secret = fs.readFileSync(box.file('board.peer'), 'utf8').trim();
  check(!args.join('\n').includes(secret), 'the secret is in neither the sidecar arguments nor its environment');
  check(args.slice(6).every((l) => l === '' || /^SystemRoot=/i.test(l)), 'the sidecar runs with an empty environment');
  fs.rmSync(stub('stub.stopped'), { force: true });
  equal(toon((await ok(await box.hand(['board', 'stop']), 'hand board stop with the sidecar running')).out).fields.board, 'stopped', 'hand board stop stops the board');
  await wait('the sidecar exits when the Board is gone: its input closed', () => fs.existsSync(stub('stub.stopped')));
  fs.rmSync(box.file('board.iroh'), { force: true });
}

async function update(box, srv) {
  const res = await ok(await box.hand(['update', '--check'], { env: { HAND_INSTALL_BASE: srv.base } }), 'hand update --check against the local release server');
  const doc = toon(res.out);
  equal(doc.fields.status, 'up to date', 'hand update --check says up to date');
  equal(doc.fields.from, `${version} stable ${commit()}`, 'the running build is the candidate');
  equal(doc.fields.to, `${version} stable ${commit()}`, 'the served build is the same commit');
  equal(doc.fields.luvus, `${luvusTested} kept`, 'the Luvus pin stays');
  check(srv.requests.some((r) => r.startsWith('/latest/download/')), 'hand update fetched from the stable channel');
}

await phase('first-run', async () => {
  await candidate();
  const srv = await serve(distDir);
  const box = new Box('first').prepare();
  try {
    const made = await cli(box, srv);
    await board(box, srv, made);
    await iroh(box, made);
    await update(box, srv);
  } finally {
    await stopAll(box);
    await srv.close();
  }
});
