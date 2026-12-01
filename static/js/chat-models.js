/*
  Which chat models a visitor may pick (static/js/chat.js).

  The page carries every configured model (the #chat-models-config island) —
  identical for every visitor, so pages stay cacheable. What this visitor
  may use depends on their plan and the API keys they stored, which only the
  browser learns (accounts.js, from /api/me) and passes in as `access`:

    { premium: bool, keys: ["anthropic", …] }   // the open-source build: {}

  A model is usable when the instance pays for it (and it is not premium, or
  the visitor is), or when the visitor holds a key for its provider. The
  server re-checks every request (AG-13), so this only shapes the picker.

  usable and choose are pure, so tests/js/chat-models.test.js covers them.
*/
(function (root, factory) {
  var api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else root.VisotoChatModels = api;
})(typeof self !== 'undefined' ? self : this, function () {
  'use strict';

  var STORAGE_KEY = 'visoto-chat-model';

  function usable(models, access) {
    var a = access || {};
    var keys = a.keys || [];
    return (models || []).filter(function (m) {
      if (m.byo && keys.indexOf(m.provider) >= 0) return true;
      return !!m.instance && (!m.premium || !!a.premium);
    });
  }

  // choose returns the id to use: the stored choice when still usable, else
  // the default, else the first usable model ("" when none).
  function choose(models, access, stored) {
    var list = usable(models, access);
    var pick = function (pred) {
      for (var i = 0; i < list.length; i++) if (pred(list[i])) return list[i].id;
      return '';
    };
    return pick(function (m) { return stored && m.id === stored; }) ||
      pick(function (m) { return m.default; }) ||
      (list[0] ? list[0].id : '');
  }

  return { usable: usable, choose: choose, STORAGE_KEY: STORAGE_KEY };
});
