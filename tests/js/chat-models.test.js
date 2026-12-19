// Tests for static/js/chat-models.js. No dependencies: run with
//   node --test tests/js/*.test.js
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const M = require('../../static/js/chat-models.js');

const models = [
  { id: 'gemini', provider: 'gemini', instance: true, default: true },
  { id: 'apertus', provider: 'infomaniak', instance: true },
  { id: 'claude-premium', provider: 'anthropic', instance: true, premium: true, byo: true },
  { id: 'claude-haiku', provider: 'anthropic', byo: true },
  { id: 'gpt', provider: 'openai', byo: true },
];
const ids = (list) => list.map((m) => m.id);

test('anonymous / open source: non-premium instance models only', () => {
  assert.deepEqual(ids(M.usable(models, {})), ['gemini', 'apertus']);
  assert.deepEqual(ids(M.usable(models, undefined)), ['gemini', 'apertus']);
});

test('premium adds premium instance models', () => {
  assert.deepEqual(ids(M.usable(models, { premium: true })), ['gemini', 'apertus', 'claude-premium']);
});

test('an own key adds every model of that provider', () => {
  assert.deepEqual(ids(M.usable(models, { keys: ['anthropic'] })), ['gemini', 'apertus', 'claude-premium', 'claude-haiku']);
  assert.deepEqual(ids(M.usable(models, { keys: ['openai'] })), ['gemini', 'apertus', 'gpt']);
});

test('choose: stored choice if usable, else the default', () => {
  assert.equal(M.choose(models, { keys: ['openai'] }, 'gpt'), 'gpt');
  assert.equal(M.choose(models, {}, 'gpt'), 'gemini'); // key gone
  assert.equal(M.choose(models, {}, 'retired'), 'gemini');
  assert.equal(M.choose(models, {}, null), 'gemini');
});

test('choose: no default → first usable, none → ""', () => {
  const byoOnly = [{ id: 'a', provider: 'anthropic', byo: true }, { id: 'b', provider: 'anthropic', byo: true }];
  assert.equal(M.choose(byoOnly, { keys: ['anthropic'] }, null), 'a');
  assert.equal(M.choose(byoOnly, {}, null), '');
});
