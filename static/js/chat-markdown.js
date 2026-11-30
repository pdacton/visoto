/*
  Markdown → HTML for chat answers (static/js/chat.js).

  An answer is model output, and the model reads endpoint data, so its text is
  untrusted: everything is HTML-escaped (quotes included) before the few
  supported constructs — [text](url), **bold**, *italic*, line breaks — are
  turned back into markup.

  A link survives only when its URL is safe (AG-46):
    - same-origin (a path such as /resource?iri=…, or a full URL on this
      origin) → an in-app link, written as path + query + fragment;
    - an absolute http(s) URL on another origin → opens in a new tab with
      rel="noopener noreferrer";
    - anything else (javascript:, data:, protocol-relative //host, …) → the
      markdown stays as plain text.

  render is pure, so tests/js/chat-markdown.test.js can cover it under node.
*/
(function (root, factory) {
  var api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else root.VisotoChatMarkdown = api;
})(typeof self !== 'undefined' ? self : this, function () {
  'use strict';

  var ESC = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
  var UNESC = { '&amp;': '&', '&lt;': '<', '&gt;': '>', '&quot;': '"', '&#39;': "'" };

  function escapeHtml(text) {
    return String(text).replace(/[&<>"']/g, function (c) { return ESC[c]; });
  }

  function unescapeHtml(text) {
    return text.replace(/&(amp|lt|gt|quot|#39);/g, function (e) { return UNESC[e]; });
  }

  // safeLink classifies a raw (unescaped) URL against the page origin:
  // { href, external } or null when it must not become a link.
  function safeLink(raw, origin) {
    if (!raw || /[\u0000- \u007f]/.test(raw)) return null;
    var u;
    try {
      u = new URL(raw, origin);
    } catch (e) {
      return null;
    }
    if (u.origin === origin && (u.protocol === 'http:' || u.protocol === 'https:')) {
      return { href: u.pathname + u.search + u.hash, external: false };
    }
    // Another origin only when written out as an absolute http(s) URL: this
    // rejects //host and /\host, which browsers resolve to another site.
    if ((u.protocol === 'http:' || u.protocol === 'https:') && /^https?:\/\//i.test(raw)) {
      return { href: u.href, external: true };
    }
    return null;
  }

  // The emphasis passes below must not reach into an href.
  function attr(href) {
    return escapeHtml(href).replace(/\*/g, '%2A');
  }

  function render(text, origin) {
    var html = escapeHtml(text == null ? '' : text);

    html = html.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, function (match, label, url) {
      var link = safeLink(unescapeHtml(url), origin);
      if (!link) return match;
      if (link.external) {
        return '<a href="' + attr(link.href) + '" target="_blank" rel="noopener noreferrer">' + label + '</a>';
      }
      return '<a href="' + attr(link.href) + '">' + label + '</a>';
    });

    html = html.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    html = html.replace(/\*([^*]+)\*/g, '<em>$1</em>');
    html = html.replace(/\n/g, '<br>');
    return html;
  }

  return { render: render, escapeHtml: escapeHtml, _safeLink: safeLink };
});
