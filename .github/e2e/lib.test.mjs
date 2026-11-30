import assert from 'node:assert/strict';
import { test } from 'node:test';
import { Box } from './lib.mjs';

test('a box turns the web pages on for every hand it runs', () => {
  process.env.HAND_WEB = '0';
  const env = new Box('web').env({}, ['bin'], 'harness');
  assert.equal(env.HAND_WEB, '1');
});

test('a box lets a check turn the web pages off', () => {
  const env = new Box('web').env({ HAND_WEB: '' }, ['bin'], 'harness');
  assert.equal(env.HAND_WEB, '');
});
