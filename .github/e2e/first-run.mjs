import fs from 'node:fs';
import net from 'node:net';
import path from 'node:path';
import { fixture } from './fixture.mjs';
import { Box, candidate, check, Client, commit, distDir, equal, exe, fails, irohVersion, lacks, luvusTested, matches, ok, phase, schema, serve, startBoard, stopAll, stub, textOf, toon, version, watcher, win } from './lib.mjs';

const missing = (h) => (h === 'commandcode' && win ? 'commandcode is unsupported on Windows' : `${h} not found on PATH`);

const peerPost = (addr, endpoint, secret, p, json) =>
  new Promise((resolve, reject) => {
    const [host, port] = addr.split(':');
    const body = JSON.stringify(json);
    const s = net.connect(Number(port), host, () => {
      s.write(`HAND-PEER 1 ${endpoint} ${secret}\nPOST ${p} HTTP/1.0\r\nHost: ${addr}\r\nContent-Type: application/json\r\nContent-Length: ${Buffer.byteLength(body)}\r\n\r\n${body}`);
    });
    let data = '';
    s.setEncoding('utf8');
    s.setTimeout(20_000, () => s.destroy(new Error('peer request timed out')));
    s.on('data', (d) => (data += d));
    s.on('error', reject);
    s.on('end', () => {
      const i = data.indexOf('\r\n\r\n');
      resolve({ status: Number(data.match(/^HTTP\/1\.\d (\d+)/)?.[1]), text: data.slice(i + 4) });
    });
  });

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
  equal(models.tables.listings.map((l) => [l.harness, l.state]), ['claude', 'codex', 'opencode', 'agy', 'copilot', 'omp', 'commandcode'].map((h) => [h, missing(h)]), 'hand models gives each harness a reason, not an error');
  check(models.tables.models.some((m) => m.harness === 'claude' && m.source === 'built-in'), 'hand models lists the built-in Claude models');
  check(!models.tables.models.some((m) => m.source === 'discovered'), 'hand models discovers no model without a harness');

  const doctor = await box.hand(['doctor']);
  await ok(doctor, 'hand doctor exits 0 with no harness installed and an empty routing.json');
  const checks = toon(doctor.out).tables.checks;
  const state = (name) => checks.find((c) => c.check === name)?.state;
  for (const name of ['luvus pin', 'hand.version', 'schema', 'fleet', 'routing.json', 'memory', 'project alpha', 'project beta']) equal(state(name), 'ok', `hand doctor: ${name} is ok`);
  if (!win) check(['ok', 'warn'].includes(state('modes')), 'hand doctor: the mode check reports a state');
  if (state('modes') === 'ok') {
    const logins = path.join(box.root, 'accounts');
    fs.mkdirSync(logins);
    fs.chmodSync(logins, 0o755);
    const open = await box.hand(['doctor']);
    fs.rmdirSync(logins);
    const modes = toon(open.out).tables.checks.find((c) => c.check === 'modes');
    check(modes?.state === 'warn' && modes.fix.includes('chmod 700'), 'hand doctor: the mode check warns when others can reach the logins of added accounts');
  }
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
  equal(state('memory limit'), 'info', 'hand doctor: the memory limit row says why there is none without a systemd user session');
  equal(state('mcp sets'), 'info', 'hand doctor: mcp sets is information only while the fleet has no set');
  equal(state('mcp secrets'), undefined, 'hand doctor: there is no mcp secrets row without a set');
  for (const name of ['update', 'notify']) equal(state(name), undefined, `hand doctor: there is no ${name} row while nothing failed`);
  check(['ok', 'info'].includes(state('desktop')), 'hand doctor: the desktop row is ok or information only');
  const beta = path.join(box.dir, 'repo-beta');
  fs.renameSync(beta, `${beta}-moved`);
  const moved = await box.hand(['doctor']);
  fs.renameSync(`${beta}-moved`, beta);
  await fails(moved, 'hand doctor fails for a project whose folder is gone', 1);
  equal(toon(moved.out).tables.checks.find((c) => c.check === 'project beta')?.state, 'fail', 'hand doctor: project beta fails while its folder is gone');
  return made;
}

async function board(box, srv, made) {
  const link = await startBoard(box);
  const id = toon(made.init.out).fields.id;
  const origin = link.origin;
  equal(link.id, id, 'the Board serves the fleet hand init named');
  equal(toon((await box.hand(['open', '--print'])).out).fields.link, `handboard://view/${id}/`, 'hand open --print prints the Desktop link, which holds no token');
  matches(link.token, /^[0-9a-f]{48}$/, 'the fleet token is 48 hex digits');
  const addr = box.read('board.addr').trim();
  equal(`http://${addr}`, origin, 'board.addr names the address the Board answers on');

  const host = new Client(origin).signIn(link);
  const proof = await new Client(origin).get(`/${id}/proof?nonce=e2e`);
  equal(proof.status, 200, 'the fleet proof answers without a session');
  matches(proof.text.trim(), /^[0-9a-f]{64}$/, 'the proof is 64 hex digits');
  const anon = await new Client(origin).get(`/${id}/api/v1/status`);
  equal(anon.status, 401, 'the API refuses a request without the session cookie');
  check(!anon.text.includes('Fix the login redirect'), 'the refusal shows nothing of the fleet');
  const wrong = await new Client(origin).signIn({ id, token: '0'.repeat(48) }).get(`/${id}/api/v1/status`);
  equal(wrong.status, 401, 'a wrong token is refused');
  const noPages = await host.get(`/${id}/`);
  equal(noPages.status, 410, 'a page route answers 410 to a request that is not a navigation, even with the session');
  matches(noPages.text, /no web pages/, 'the 410 says the Board has no web pages');
  for (const route of ['/', `/${id}/`, `/${id}/tasks`, `/${id}/pair`]) {
    const landing = await new Client(origin, { 'Sec-Fetch-Mode': 'navigate' }).raw(route);
    equal(landing.status, 200, `a browser navigation to ${route} answers the landing page`);
    matches(landing.text, /<code>hand open<\/code>/, `the landing page at ${route} points to hand open`);
    lacks(landing.text, /<script|Fix the login redirect/, `the landing page at ${route} has no script and nothing of the fleet`);
  }
  equal((await host.get(`/${id}/events`)).status, 410, '/events is not served');
  equal((await host.get('/')).status, 410, 'the fleet list page is not served');

  const api = await host.get(`/${id}/api/v1/status`);
  equal(api.status, 200, '/api/v1/status answers with the board session');
  matches(api.headers.get('content-type') ?? '', /application\/json/, '/api/v1 returns JSON');
  const envelope = JSON.parse(api.text);
  equal([envelope.version, envelope.fleet.id], [1, id], 'the API envelope names v1 and the fleet');
  check(Boolean(envelope.cursor) && envelope.cursor === api.headers.get('x-hand-cursor'), 'the API response carries the same cursor header');
  equal(envelope.data.limits, [], 'status carries an empty list of usage limits');
  equal(envelope.data.shares, [], 'status carries an empty list of shares');
  equal(envelope.data.screens_in_cursor, true, 'the status cursor covers worker screens');
  equal((await host.get(`/${id}/api/v1/status?since=${encodeURIComponent(envelope.cursor)}`)).status, 304, 'the same cursor is not modified');
  equal((await new Client(origin).get(`/${id}/api/v1/status`)).status, 401, '/api/v1 refuses a request without a session');
  const mcp = await host.get(`/${id}/api/v1/mcp`);
  equal(mcp.status, 200, '/api/v1/mcp answers with the board session');
  equal(typeof JSON.parse(mcp.text).data.default, 'string', '/api/v1/mcp holds the fleet default as a string');
  equal([JSON.parse(mcp.text).data.sets, JSON.parse(mcp.text).data.findings], [[], []], '/api/v1/mcp lists no set and no finding in a fresh fleet');
  equal(JSON.parse(mcp.text).data.services, [], '/api/v1/mcp lists no shared service in a fresh fleet');
  const planted = ['gh', 'p_', 'E2E'.repeat(12)].join('');
  const command = 'hand-e2e-command-that-no-answer-may-hold';
  fs.mkdirSync(path.join(box.fleet, 'mcp'), { recursive: true });
  fs.writeFileSync(path.join(box.fleet, 'mcp', 'web.json'), JSON.stringify({ mcpServers: { s: { command, env: { API_TOKEN: planted } } } }));
  fs.writeFileSync(path.join(box.fleet, 'mcp', 'bad.json'), `{"mcpServers": {"s": "${planted}"`);
  const sets = await host.get(`/${id}/api/v1/mcp`);
  const setsData = JSON.parse(sets.text).data;
  equal(setsData.sets.map((s) => [s.name, s.state, s.servers.map((v) => v.name)]), [['bad', 'invalid', []], ['web', 'ok', ['s']]], '/api/v1/mcp lists each set with its state and server names');
  equal(setsData.findings, [{ path: 'web.s.env.API_TOKEN' }], '/api/v1/mcp names the path of a literal secret');
  check(!sets.text.includes(planted), '/api/v1/mcp holds no literal secret of a set file');
  check(!sets.text.includes(command), '/api/v1/mcp holds no command of a set file');
  const mcpList = await ok(await box.hand(['mcp', 'list']), 'hand mcp list');
  check(!mcpList.out.includes(planted) && toon(mcpList.out).tables.sets.length === 2, 'hand mcp list shows both sets and no value');
  fs.rmSync(path.join(box.fleet, 'mcp'), { recursive: true, force: true });
  equal((await new Client(origin).get(`/${id}/api/v1/mcp`)).status, 401, '/api/v1/mcp refuses a request without a session');

  const doc = await host.get(`/${id}/api/v1/doc/docs/export-notes.md`);
  equal(doc.status, 200, 'the document endpoint serves a file inside the fleet folder');
  equal([JSON.parse(doc.text).data.kind, JSON.parse(doc.text).data.name], ['markdown', 'export-notes.md'], 'the document endpoint names the Markdown file');
  matches((await host.get(`/${id}/api/v1/doc/docs/export-notes.md?raw`)).text, /^# Export notes/, 'the raw file is served too');
  matches(JSON.parse((await host.get(`/${id}/api/v1/doc/docs/nested/log.txt?from=1&lines=5`)).text).data.lines.join('\n'), /line one/, 'the document endpoint shows a text file by lines');
  const token = fs.readFileSync(path.join(box.fleet, 'board.token'), 'utf8').trim();
  for (const refused of ['hand.db', 'board.token', 'AGENTS.md', 'luvus/note.txt', 'locks/note.txt', 'projects/note.txt', 'backups/note.txt', 'cache/note.txt', '.claude']) {
    const res = await host.get(`/${id}/api/v1/doc/${refused}`);
    check(res.status === 403 && JSON.parse(res.text).error.code === 'forbidden' && !res.text.includes('SQLite format') && !res.text.includes(token), `the document endpoint refuses ${refused}`);
  }
  const climbed = await host.raw(`/${id}/api/v1/doc/docs/../hand.db`);
  check(climbed.status !== 200 && !climbed.text.includes('SQLite format'), `the document endpoint does not serve hand.db through a .. segment (${climbed.status})`);
  const encoded = await host.raw(`/${id}/api/v1/doc/docs/%2e%2e/hand.db`);
  check(encoded.status !== 200 && !encoded.text.includes('SQLite format'), `the document endpoint does not serve hand.db through an encoded .. segment (${encoded.status})`);
  equal((await new Client(origin).get(`/${id}/api/v1/doc/docs/export-notes.md`)).status, 401, 'the document endpoint refuses a request without a session');

  equal(toon((await box.hand(['open', '--print', '--doc', 'docs/export-notes.md'])).out).fields.link, `handboard://view/${id}/doc/docs/export-notes.md`, 'hand open --print --doc links the Desktop document viewer');
  for (const refused of ['../hand.db', '/etc/hosts', 'hand.db', 'luvus/note.txt', 'locks/note.txt', 'projects/note.txt', 'backups/note.txt', 'cache/note.txt', '.claude']) {
    await fails(await box.hand(['open', '--print', '--doc', refused]), `hand open --doc refuses ${refused}`, 2);
  }

  const funnel = await new Client(origin, { 'Tailscale-Funnel-Request': '?1' }).signIn(link).get(`/${id}/api/v1/status`);
  equal(funnel.status, 403, 'a Tailscale Funnel request is refused');
  matches(textOf(funnel.text), /does not answer the public internet/, 'the Funnel refusal says why');

  const csrf = JSON.parse((await host.get(`/${id}/api/v1/session`)).text).data.csrf;
  check(Boolean(csrf), 'the host session carries a form token');
  const gone = await host.api(`/${id}/api/v1/phone/code`, { base: origin }, csrf);
  equal([gone.status, JSON.parse(gone.text).error.code], [404, 'not_found'], 'the pairing code route is gone');
  const noSidecar = await host.api(`/${id}/api/v1/phone/app`, undefined, csrf);
  equal([noSidecar.status, JSON.parse(noSidecar.text).error.code], [409, 'conflict'], 'no app link is made while the sidecar is not ready');
  const unproved = await host.api(`/${id}/api/v1/phone/app`, { fleets: ['f00000000e0aa'] }, csrf);
  equal([unproved.status, JSON.parse(unproved.text).error.code], [403, 'forbidden'], 'a fleet the session does not prove is refused before anything is made');

  const proxy = { 'X-Forwarded-For': '100.64.0.2', 'X-Forwarded-Proto': 'https' };
  const phone = new Client(origin, proxy);
  equal((await phone.get(`/${id}/api/v1/status`)).status, 403, 'a proxied request is refused the API');
  equal((await phone.get(`/${id}/alerts/feed?wait=0`)).status, 403, 'an unpaired request is refused the alert feed');
  const feed = await host.get(`/${id}/alerts/feed?wait=0`);
  equal(feed.status, 200, 'the host reads the alert feed');
  matches(feed.headers.get('content-type') ?? '', /^application\/json/, 'the feed is JSON');
  check(feed.headers.get('content-length') === String(Buffer.byteLength(feed.text)), 'the feed has a Content-Length');
  const feedBody = JSON.parse(feed.text);
  equal([feedBody.version, feedBody.fleet.id, Array.isArray(feedBody.alerts), typeof feedBody.cursor], [1, id, true, 'number'], 'the feed names its version and fleet');

  const worker = await new Client(origin, proxy).get('/sw.js');
  check(worker.status === 200 && /javascript/.test(worker.headers.get('content-type') ?? ''), '/sw.js answers 200 as JavaScript');
  matches(worker.text, /registration\.unregister\(\)/, 'the worker unregisters itself');
  lacks(worker.text, /"fetch"/, 'the worker has no fetch handler');

  const alerts = await host.get(`/${id}/api/v1/alerts`);
  equal(alerts.status, 200, 'the host reads the alerts');
  equal(typeof JSON.parse(alerts.text).data.slow_after_seconds, 'number', 'the alerts say when a receipt is slow');
  equal((await host.get(`/${id}/api/v1/status`)).status, 200, 'the host stays signed in');
  const gc = JSON.parse((await host.get(`/${id}/api/v1/gc?older_than=30d`)).text).data;
  equal([gc.older_than, gc.total_files, gc.groups.length, typeof gc.digest], ['30d', 0, 0, 'string'], 'the host reads the old files: none in a new fleet');
  const stale = await host.api(`/${id}/api/v1/gc`, { older_than: '30d', groups: ['reports/t1'], expect_files: 0, expect_bytes: 0, digest: 'stale' }, csrf);
  equal([stale.status, JSON.parse(stale.text).error.code], [409, 'conflict'], 'a removal against a stale digest is refused');

  const brief = path.join(box.dir, 'brief.md');
  fs.writeFileSync(brief, 'Change the redirect so that people land on the home page after signing in.\n');
  await ok(await box.hand(['task', 'start', 't1']), 'hand task start t1');
  await ok(await box.hand(['attempt', 'start', '--harness', 'claude', '--model', 'sonnet', '--effort', 'low', '--prompt-file', brief, 't1'], { harness: stub(box), timeout: 180_000 }), 'attempt start with a stand-in harness');
  try {
    await watcher(box);
    const asked = toon((await ok(await box.hand(['decision', 'ask', '--to', 'a1', '--file', '-', 't1'], { input: 'Which colour?\n\n1. red\n2. blue\n' }), 'hand decision ask --to a1')).out).fields.decision;
    const routed = await host.api(`/${id}/api/v1/decision/${asked}/answer`, { choice: '2. blue' }, csrf);
    const receipt = `${asked} answered · Hand sends it to a1`;
    equal([routed.status, JSON.parse(routed.text).receipt, decodeURIComponent(routed.headers.get('x-hand-receipt') ?? '')], [200, receipt, receipt], 'the receipt of a routed answer names the worker');
    await ok(await box.hand(['watch', 'stop']), 'hand watch stop with a routed answer');
  } finally {
    await ok(await box.hand(['attempt', 'stop', 'a1']), 'attempt stop a1');
  }
  await ok(await box.hand(['attempt', 'clean', 'a1']), 'attempt clean a1');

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

async function secondFleet(box, link) {
  const init = toon((await ok(await box.hand(['init', '--name', 'second'], { cwd: box.second }), 'hand init makes a second local fleet')).out).fields;
  check(Boolean(init.id) && init.id !== link.id, `the second fleet has an identity of its own: ${init.id} beside ${link.id}`);
  equal(toon((await ok(await box.hand(['board', 'start'], { cwd: box.second }), 'the running Board answers for the second fleet')).out).fields.board, 'running', "the second fleet's hand board start finds the running Board");
  const token = fs.readFileSync(path.join(box.second, 'board.token'), 'utf8').trim();
  check(Boolean(token) && token !== link.token, "the second fleet has a token of its own, not the first fleet's");
  return { id: init.id, token };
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
  const host = new Client(link.origin).signIn(link);
  const phoneState = JSON.parse((await host.get(`/${id}/api/v1/phone`)).text).data;
  equal([phoneState.iroh.state, phoneState.iroh.id], ['ready', endpoint], 'the Companion state shows the sidecar ready, with its endpoint ID');
  const csrf = JSON.parse((await host.get(`/${id}/api/v1/session`)).text).data.csrf;
  const app = await host.api(`/${id}/api/v1/phone/app`, undefined, csrf);
  equal(app.status, 200, 'the host asks for a Hand app link');
  const appLink = JSON.parse(app.text).data.app.link;
  equal(JSON.parse(app.text).data.app.fleets.map((f) => f.id), [id], 'the app link answers the fleets it pairs: this fleet alone');
  const goneAgain = await host.api(`/${id}/api/v1/phone/code`, { base: link.origin }, csrf);
  equal([goneAgain.status, JSON.parse(goneAgain.text).error.code], [404, 'not_found'], 'the pairing code route stays gone with the sidecar ready');
  const staleBase = await host.api(`/${id}/api/v1/phone/app`, { base: link.origin }, csrf);
  equal([staleBase.status, JSON.parse(staleBase.text).error.code], [400, 'bad_request'], 'an app link request with the old base key is refused');
  const appShown = appLink.replace(/&c=[0-9A-Z]{10}/, '&c=**********');
  matches(appLink, new RegExp(`^handboard://c#v=1&e=${endpoint}&f=${id}&c=[0-9A-Z]{10}&r=https%3A%2F%2Frelay\\.example\\.test\\.%2F(&n=[^&]+)?$`), 'the Hand app link is canonical, with this fleet and the relay', appShown);
  const args = fs.readFileSync(stub('stub.args'), 'utf8').split('\n');
  equal(args.slice(0, 6).filter((_, i) => i % 2 === 0), ['--board', '--secret-file', '--key-dir'], 'the sidecar was started with the board address, the secret file and the key folder');
  equal([path.basename(args[3]), path.basename(args[5]), path.dirname(args[3]) === path.dirname(args[5])], ['board.peer', 'iroh', true], 'the secret file and the key folder sit together in the Hand home');
  matches(args[1], /^127\.0\.0\.1:[0-9]+$/, 'the sidecar is pointed at a loopback peer listener');
  const secret = fs.readFileSync(box.file('board.peer'), 'utf8').trim();
  check(!args.join('\n').includes(secret), 'the secret is in neither the sidecar arguments nor its environment');
  check(args.slice(6).every((l) => l === '' || /^SystemRoot=/i.test(l)), 'the sidecar runs with an empty environment');
  const code = appLink.match(/&c=([0-9A-Z]{10})/)[1];
  const pairBody = { code, name: 'E2E phone' };
  const codeOf = async (p) => { const r = await p; return [r.status, JSON.parse(r.text).error?.code]; };
  equal(await codeOf(host.api(`/${id}/api/v1/pair`, pairBody)), [403, 'forbidden'], 'a pairing request on the loopback listener is refused');
  const proxied = new Client(link.origin, { 'X-Forwarded-For': '100.64.0.2', 'X-Forwarded-Proto': 'https' });
  equal(await codeOf(proxied.api(`/${id}/api/v1/pair`, pairBody)), [403, 'forbidden'], 'a proxied request cannot pair: only a peer with its own key can');
  equal(JSON.parse((await host.get(`/${id}/api/v1/phone`)).text).data.devices, [], 'the refused pairings paired no Companion');
  const paired = await peerPost(args[1], endpoint, secret, `/${id}/api/v1/pair`, pairBody);
  equal(paired.status, 200, 'the same code, refused twice, still pairs a peer with its own key');
  equal(JSON.parse(paired.text).data.fleets[0].cookie_name, `hand_phone_${id}`, 'the pair answer carries the fleet cookie name');
  equal(JSON.parse((await host.get(`/${id}/api/v1/phone`)).text).data.devices.length, 1, 'the host lists the paired Companion');
  equal(await codeOf(peerPost(args[1], endpoint, secret, `/${id}/api/v1/pair`, pairBody)), [403, 'code_used'], 'a code works once');
  const other = await secondFleet(box, link);
  const foreign = `f${'0'.repeat(12)}`;
  const both = new Client(link.origin);
  both.jar.set(`hand_board_${id}`, link.token);
  both.jar.set(`hand_board_${other.id}`, other.token);
  both.jar.set(`hand_board_${foreign}`, '0'.repeat(48));
  const twoState = JSON.parse((await both.get(`/${id}/api/v1/phone`)).text).data;
  const proven = twoState.fleets.map((f) => f.id);
  check(proven.includes(id), `the Companion state covers ${id}, the fleet its hand_board_${id} cookie proves`);
  check(proven.includes(other.id), `the Companion state covers ${other.id}, the fleet its hand_board_${other.id} cookie proves`);
  equal(proven, [id, other.id], `the Companion state covers exactly the fleets the two cookies prove: ${id} and ${other.id}`);
  equal(twoState.fleets.map((f) => [f.name, Boolean(f.current)]), [['fleet', true], ['second', false]], 'the Companion state names each fleet it covers and marks the fleet the request is for');
  check(!twoState.fleets.some((f) => f.id === foreign), `the Companion state does not address ${foreign}, a fleet the cookies do not prove`);
  const without = await new Client(link.origin).signIn(link).api(`/${id}/api/v1/phone/app`, { fleets: [other.id] }, csrf);
  equal([without.status, JSON.parse(without.text).error.code], [403, 'forbidden'], `an app link for the second fleet is refused without its cookie: ${other.id}`);
  const withBoth = await both.api(`/${id}/api/v1/phone/app`, { fleets: [other.id] }, csrf);
  equal(withBoth.status, 200, "the host mints an app link with both fleets' cookies");
  const pairedBoth = JSON.parse(withBoth.text).data;
  equal(pairedBoth.app.fleets.map((f) => f.id), [id, other.id], `the app link pairs the fleets the two cookies prove: ${id} and ${other.id}`);
  matches(pairedBoth.app.link, new RegExp(`^handboard://c#v=1&e=${endpoint}&f=${id}&c=[0-9A-Z]{10}&r=`), 'the app link names this fleet as the host, with a code for both', pairedBoth.app.link.replace(/&c=[0-9A-Z]{10}/, '&c=**********'));
  const foreignLink = await both.api(`/${id}/api/v1/phone/app`, { fleets: [foreign] }, csrf);
  equal([foreignLink.status, JSON.parse(foreignLink.text).error.code], [403, 'forbidden'], `an app link naming ${foreign} is refused: the cookies do not prove it`);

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
