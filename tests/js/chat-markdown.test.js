// Tests for static/js/chat-markdown.js. No dependencies: run with
//   node --test tests/js/*.test.js
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const M = require('../../static/js/chat-markdown.js');

const ORIGIN = 'https://visoto.example';
const render = (t) => M.render(t, ORIGIN);

test('same-origin resource links stay in-app links', () => {
  assert.equal(
    render('[Bern](/resource?iri=https%3A%2F%2Fld.admin.ch%2Fcanton%2F2&endpoint=lindas)'),
    '<a href="/resource?iri=https%3A%2F%2Fld.admin.ch%2Fcanton%2F2&amp;endpoint=lindas">Bern</a>');
  assert.equal(render('[x](https://visoto.example/a?b=1#c)'), '<a href="/a?b=1#c">x</a>');
});

test('external http(s) links open in a new tab', () => {
  assert.equal(render('[docs](https://example.org/p)'),
    '<a href="https://example.org/p" target="_blank" rel="noopener noreferrer">docs</a>');
});

test('dangerous or ambiguous URLs stay plain text', () => {
  for (const url of [
    'javascript:alert(1)',
    'JaVaScRiPt:alert(1)',
    'data:text/html,<b>x</b>',
    'vbscript:msgbox(1)',
    '//evil.example/x',
    '/\\evil.example/x',
    'mailto:a@b.c',
  ]) {
    const out = render('[click](' + url + ')');
    assert.ok(!out.includes('<a'), url + ' became a link: ' + out);
  }
});

test('quotes cannot break out of an attribute', () => {
  const out = render('[x](/a"onmouseover="alert(1))');
  assert.ok(!/onmouseover="/.test(out), out);
  assert.ok(!out.includes('"onmouseover'), out);
});

test('text is escaped, including quotes', () => {
  assert.equal(render('<img src=x onerror="a">'), '&lt;img src=x onerror=&quot;a&quot;&gt;');
});

test('emphasis and line breaks still render, and do not reach into an href', () => {
  assert.equal(render('**bold** and *it*\nnext'), '<strong>bold</strong> and <em>it</em><br>next');
  assert.equal(render('[a](/x*y*z)'), '<a href="/x%2Ay%2Az">a</a>');
});
