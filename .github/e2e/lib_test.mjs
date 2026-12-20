import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { fleetHomeError, refuseFleetHome } from './lib.mjs';

const libPath = path.join(path.dirname(fileURLToPath(import.meta.url)), 'lib.mjs');

function guardBase() {
  let base = fs.mkdtempSync(path.join(os.tmpdir(), 'hand-guard-'));
  if (fleetHomeError('E2E_TMP', base) === null) return base;
  fs.rmSync(base, { recursive: true, force: true });
  if (process.platform === 'win32') throw new Error(`the test temp folder is inside a fleet home: ${base}`);
  base = fs.mkdtempSync('/tmp/hand-guard-');
  assert.equal(fleetHomeError('E2E_TMP', base), null, `the fallback temp folder ${base} is inside a fleet home`);
  return base;
}

test('refuses E2E_TMP, E2E_DIST and HAND_HOME inside a fleet home', (t) => {
  const base = guardBase();
  t.after(() => fs.rmSync(base, { recursive: true, force: true }));
  const fleet = path.join(base, 'fleet');
  const nested = path.join(fleet, 'nested');
  fs.mkdirSync(nested, { recursive: true });
  fs.writeFileSync(path.join(fleet, 'hand.db'), 'not a real database\n');
  const plain = path.join(base, 'plain');
  fs.mkdirSync(plain, { recursive: true });

  const cases = [
    ['E2E_TMP is the fleet home', 'E2E_TMP', fleet, true],
    ['E2E_TMP is a subfolder of the fleet home', 'E2E_TMP', nested, true],
    ['E2E_TMP is a missing subfolder of the fleet home', 'E2E_TMP', path.join(fleet, 'missing', 'deeper'), true],
    ['E2E_DIST is inside the fleet home', 'E2E_DIST', nested, true],
    ['HAND_HOME is the fleet home', 'HAND_HOME', fleet, true],
    ['HAND_HOME is a subfolder of the fleet home', 'HAND_HOME', nested, true],
    ['E2E_TMP is a normal temp folder', 'E2E_TMP', path.join(plain, 'work'), false],
    ['HAND_HOME is a normal temp folder', 'HAND_HOME', path.join(plain, 'home'), false],
  ];

  const link = path.join(base, 'link');
  let linked = false;
  try {
    fs.symlinkSync(fleet, link, 'dir');
    linked = true;
  } catch {}
  if (linked) cases.push(['E2E_TMP follows a symlink into the fleet home', 'E2E_TMP', path.join(link, 'nested'), true]);

  for (const [name, variable, value, refuse] of cases) {
    const err = fleetHomeError(variable, value);
    if (!refuse) {
      assert.equal(err, null, `${name}: fleetHomeError(${variable}, ${value}) = ${err}`);
      assert.doesNotThrow(() => refuseFleetHome(variable, value), name);
      continue;
    }
    assert.ok(err, `${name}: fleetHomeError(${variable}, ${value}) = null`);
    for (const want of [variable, value, 'fleet home', 'hand.db']) assert.ok(err.includes(want), `${name}: ${err} names ${want}`);
    assert.throws(() => refuseFleetHome(variable, value), (e) => e.message.includes(variable) && e.message.includes(value), name);
  }
});

test('refuses at import time before any script runs', (t) => {
  const base = guardBase();
  t.after(() => fs.rmSync(base, { recursive: true, force: true }));
  const fleet = path.join(base, 'fleet');
  fs.mkdirSync(fleet, { recursive: true });
  fs.writeFileSync(path.join(fleet, 'hand.db'), 'not a real database\n');
  const plain = path.join(base, 'plain');
  fs.mkdirSync(plain, { recursive: true });
  const url = pathToFileURL(libPath).href;
  for (const [variable, env] of [
    ['E2E_TMP', { E2E_TMP: fleet, E2E_DIST: '', HAND_HOME: '' }],
    ['E2E_DIST', { E2E_TMP: plain, E2E_DIST: path.join(fleet, 'nested'), HAND_HOME: '' }],
    ['HAND_HOME', { E2E_TMP: plain, E2E_DIST: '', HAND_HOME: path.join(fleet, 'nested') }],
  ]) {
    const res = spawnSync(process.execPath, ['--input-type=module', '-e', `import ${JSON.stringify(url)}`], {
      cwd: path.dirname(path.dirname(path.dirname(libPath))),
      env: { ...process.env, ...env },
      encoding: 'utf8',
    });
    assert.notEqual(res.status, 0, `${variable}: importing lib.mjs with ${variable} inside a fleet home succeeded`);
    assert.match(res.stderr, new RegExp(`${variable} .*fleet home`), `${variable}: ${res.stderr}`);
  }
  const ok = spawnSync(process.execPath, ['--input-type=module', '-e', `import ${JSON.stringify(url)}`], {
    cwd: path.dirname(path.dirname(path.dirname(libPath))),
    env: { ...process.env, E2E_TMP: plain, E2E_DIST: '', HAND_HOME: '' },
    encoding: 'utf8',
  });
  assert.equal(ok.status, 0, `importing lib.mjs with a normal E2E_TMP failed: ${ok.stderr}`);
});
