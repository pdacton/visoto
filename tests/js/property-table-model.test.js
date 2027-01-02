'use strict';
const test = require('node:test');
const assert = require('node:assert');
const M = require('../../static/js/property-table-model.js');

const lit = (v) => ({ Type: 'literal', Value: v, DisplayText: v });
const iri = (v, label) => ({ Type: 'uri', Value: v, DisplayText: label });
const sample = () => M.toRows({
  terms: [iri('e:1', 'One'), iri('e:2', 'Two'), lit('b'), lit('a'), lit('9'), lit('10')],
  keys: [0, 1],
  cells: [[0, 0, 2], [0, 0, 3], [1, 0, 3], [0, 1, 4], [1, 1, 5]]
}, ['c1', 'c2']);

test('flat cells are grouped into lists, and an entity without values stays', () => {
  const rows = sample();
  assert.deepStrictEqual(rows.map((r) => M.cellText(r.c1)), ['b; a', 'a']);
  const bare = M.toRows({ terms: [iri('e:1', 'One')], keys: [0], cells: [] }, ['c1']);
  assert.deepStrictEqual(bare[0].c1, []);
});

test('ungroup splits only the named column and leaves the source alone', () => {
  const rows = sample();
  const out = M.ungroup(rows, 'c1');
  assert.deepStrictEqual(out.map((r) => [M.cellText(r.key), M.cellText(r.c1), M.cellText(r.c2)]),
    [['One', 'b', '9'], ['One', 'a', '9'], ['Two', 'a', '10']]);
  assert.strictEqual(rows[0].c1.length, 2);
  assert.strictEqual(M.ungroup(rows, 'c2'), rows, 'single-valued: nothing to split');
  assert.strictEqual(M.ungroup(rows, ''), rows);
});

test('cells compare as numbers only when the whole text is one', () => {
  assert.ok(M.compareCells([lit('9')], [lit('10')]) < 0);
  assert.ok(M.compareCells([lit('12 Main St')], [lit('9 Main St')]) < 0);
  assert.ok(M.compareCells([], [lit('a')]) < 0);
});

test('facet values count entities and use the IRI for iri columns', () => {
  assert.deepStrictEqual(M.facetValues(sample(), 'c1', 'string').map((v) => [v.value, v.count]), [['a', 2], ['b', 1]]);
  assert.strictEqual(M.facetValues(sample(), 'key', 'iri')[0].value, 'e:1');
});

test('params address each filter by its column position', () => {
  const p = M.params(
    [{ id: '@identifier', field: 'c4', type: '' }, { id: 'http://p/a>http://p/b', field: 'c2', type: 'number' }],
    {
      key: { control: 'text', type: 'string', term: 'x', noValue: false },
      c2: { control: 'range', type: 'number', min: '1', max: '', noValue: true }
    }, 'find');
  assert.deepStrictEqual(p.col, ['@identifier', 'number http://p/a>http://p/b']);
  assert.strictEqual(p['f.key'], 'x');
  assert.strictEqual(p['f.1.min'], '1');
  assert.strictEqual(p['f.1.max'], undefined);
  assert.strictEqual(p['f.1.novalue'], '1');
  assert.strictEqual(p['f.0.as'], undefined);
  assert.strictEqual(p.q, 'find');
});

test('saved columns survive a template change and junk', () => {
  const store = (v) => ({ getItem: () => v });
  assert.deepStrictEqual(
    M.readSaved(store('[{"id":"@gone"},{"id":"@here"},{"id":"http://p"},null]'), 'k', ['@here']).map((c) => c.id),
    ['@here', 'http://p']);
  assert.strictEqual(M.readSaved(store('{oops'), 'k', []), null);
  assert.strictEqual(M.readSaved(store(null), 'k', []), null);
});
