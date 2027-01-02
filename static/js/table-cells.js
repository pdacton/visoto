/*
  What a cell looks like, shared by the two Tabulator tables: sparql-table.js
  (rows of a query) and property-table.js (entities with property columns).
  Bindings are the server's {Type, Value, DisplayText} objects.
*/
(function () {
  'use strict';

  function escapeHtml(text) {
    if (!text) return '';
    var div = document.createElement('div');
    div.textContent = text;
    return div.innerHTML;
  }

  function renderBinding(binding) {
    if (!binding) return '';
    // A blank node's label means nothing outside its result set, so it is not
    // shown and not linked as a resource. The badge jumps to the blank-node
    // tree in the Data view (#blank-nodes), where the content is readable.
    if (binding.Type === 'bnode') {
      var text = escapeHtml(vsT('js.table.blankNode', 'blank node'));
      return document.getElementById('blank-nodes') || document.querySelector('[hx-get*="anchor=blank-nodes"]')
        ? '<a href="#blank-nodes" class="badge bg-secondary-lt text-decoration-none">' + text + '</a>'
        : '<span class="badge bg-secondary-lt">' + text + '</span>';
    }
    if (binding.Type === 'uri') {
      var display = escapeHtml(binding.DisplayText || binding.Value);
      return '<a href="' + escapeHtml(visotoResourceHref(binding.Value)) + '">' + display + '</a>';
    }
    // A LITERAL holding an http(s) URL is a link out of Visoto, not a resource
    // to explore — an IRI above stays a resource link. A template projects
    // STR(?url) to get this (classes/rico%3AInstantiation.html: the media URL
    // of a digital copy, clickable straight from the table). Built through the
    // DOM so outerHTML escapes the href; escapeHtml leaves quotes alone.
    if (binding.Type === 'literal' && /^https?:\/\/\S+$/.test(binding.Value || '')) {
      var a = document.createElement('a');
      a.href = binding.Value;
      a.target = '_blank';
      a.rel = 'noopener';
      a.textContent = binding.DisplayText || binding.Value;
      return a.outerHTML;
    }
    return escapeHtml(binding.DisplayText || binding.Value);
  }

  // Header sort icon: Tabler's three-state chevrons (Lucide chevrons-up-down /
  // chevron-up / chevron-down) instead of Tabulator's border triangle. Inline SVG
  // rather than <i data-lucide>, because Tabulator re-renders this on every sort
  // change and a placeholder would flash empty until the next createIcons().
  // Colour and size live in tabulator_overrides.css (.tabulator-col-sorter).
  var SORT_ICON_PATHS = {
    none: '<path d="m7 15 5 5 5-5"/><path d="m7 9 5-5 5 5"/>',
    asc: '<path d="m18 15-6-6-6 6"/>',
    desc: '<path d="m6 9 6 6 6-6"/>'
  };
  function headerSortElement(column, dir) {
    return '<svg class="vs-sort-icon" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none"' +
      ' stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
      (SORT_ICON_PATHS[dir] || SORT_ICON_PATHS.none) + '</svg>';
  }

  function paginationLangs() {
    return {
      "default": { "pagination": {
        "first": "<i data-lucide='chevrons-left'></i>", "first_title": vsT("js.table.firstPage", "First Page"),
        "prev": "<i data-lucide='chevron-left'></i>", "prev_title": vsT("js.table.prevPage", "Prev Page"),
        "next": "<i data-lucide='chevron-right'></i>", "next_title": vsT("js.table.nextPage", "Next Page"),
        "last": "<i data-lucide='chevrons-right'></i>", "last_title": vsT("js.table.lastPage", "Last Page")
      }}
    };
  }

  // Tabulator's `placeholder` option: what an empty table says. ready() tells
  // whether it is empty because nothing matches rather than still loading. The
  // blank is a space because Tabulator never asks again after an empty string.
  function placeholder(ready) {
    return function () {
      return ready() ? escapeHtml(vsT('js.table.noRows', 'No matching entries')) : ' ';
    };
  }

  // SheetJS is large and only an Excel export needs it, so it is loaded on the
  // first one. base.html holds the tag, with its version and hash, in an inert
  // <template>. Runs fn once the library is there; a failure shows on the table.
  var xlsxLoading;
  function withXLSX(table, fn) {
    if (!xlsxLoading) {
      xlsxLoading = new Promise(function (resolve, reject) {
        var tag = document.getElementById('xlsx-library').content.querySelector('script');
        var script = document.importNode(tag, true);
        script.onload = resolve;
        script.onerror = function () {
          script.remove();
          xlsxLoading = null; // the next click tries again
          reject(new Error('could not load ' + script.src));
        };
        document.head.appendChild(script);
      });
    }
    return xlsxLoading.then(fn).catch(function (e) {
      console.warn('xlsx export:', e);
      table.alert(escapeHtml(vsT('js.table.exportFailed', 'The Excel export failed.')), 'error');
      setTimeout(function () { table.clearAlert(); }, 4000);
    });
  }

  window.VisotoTableCells = {
    escapeHtml: escapeHtml,
    renderBinding: renderBinding,
    headerSortElement: headerSortElement,
    paginationLangs: paginationLangs,
    placeholder: placeholder,
    withXLSX: withXLSX
  };
})();
