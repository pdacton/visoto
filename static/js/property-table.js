/*
  Behaviour of the propertyTable partial (templates/partials/property-table.html):
  one row per instance of a class, one column per property, and a picker to add
  or remove columns.

  Two places can answer a filter. While the loaded rows are the whole class, they
  do, instantly. Otherwise the loaded rows are only a sample, so filters — and the
  search box, on Enter — go to the server, which applies all of them together
  over the full class (/api/property-table/:id). Until that answer arrives the
  table keeps its rows, so more filters can be entered meanwhile; each one replaces
  the search under way. Only text typed in the search box previews on loaded rows.

  Multi-valued cells are grouped in the browser. Sorting or grouping by such a
  column ungroups it, one row per value; sorting by another column groups it again.
*/
(function () {
  'use strict';

  var MODEL = window.VisotoPropertyTable;
  var KEY = 'key';

  function init(root) {
    var CFG;
    try {
      CFG = JSON.parse(root.querySelector('[data-property-config]').innerHTML.trim());
    } catch (e) { return; }
    var FACETS = window.VisotoFacets, CELLS = window.VisotoTableCells;
    var prefixes = window.VisotoPrefixes.fromPage();
    function part(name) { return root.querySelector('[data-property-part="' + name + '"]'); }
    var searchEl = part('search'), searchAllEl = part('search-all'), groupEl = part('group');
    var statusEl = part('status'), statusTextEl = part('status-text'), resetEl = part('reset');

    // ---- columns ----
    var declared = FACETS.readColumns(CFG.id).map(function (d) {
      return { id: '@' + d.name, label: d.label || d.name, decl: d };
    });
    var endpointSlug = VisotoApi.defaults().endpoint || '';
    var STORE_KEY = 'vs-property-columns:' + endpointSlug + ':' + CFG.iri + ':' + CFG.id;
    // What the table shows until the user chooses: the declared columns, or with
    // CFG.auto the ones the server picks; null while it has not been asked.
    var defaults = CFG.auto ? null : declared;
    var nextField = 1;
    var columns = []; // shown, in order: { id, label, decl, field, spec, type }

    function makeColumn(id, label) {
      var d = declared.filter(function (c) { return c.id === id; })[0];
      return { id: id, label: d ? d.label : (label || curie(id)), decl: d && d.decl, field: 'c' + nextField++ };
    }
    function curie(id) {
      return id.split('>').map(function (iri) {
        var c = prefixes.compact(iri);
        return c ? c.prefix + ':' + c.local : iri;
      }).join(' / ');
    }
    function loadColumns() {
      var saved = MODEL.readSaved(window.localStorage, STORE_KEY, declared.map(function (d) { return d.id; }));
      var lang = VisotoApi.defaults().lang;
      if (!saved) return loadDefaults().then(function (list) {
        columns = list.map(function (c) { return makeColumn(c.id, c.label); });
      });
      columns = saved.map(function (c) {
        // A saved label is in the language it was picked in.
        return makeColumn(c.id, c.lang === undefined || c.lang === lang ? c.label : '');
      });
      return Promise.resolve();
    }
    // Resolves to the default columns; never rejects.
    function loadDefaults() {
      if (defaults) return Promise.resolve(defaults);
      return fetch(VisotoApi.url(routeURL('/columns'), { iri: CFG.iri, src: null }), FACETS.fetchOptions({ headers: { Accept: 'application/json' } }))
        .then(function (r) { if (!r.ok) throw vsHttpError(r.status); return r.json(); })
        .then(function (resp) {
          if (resp.error) throw new Error(resp.error);
          defaults = resp.columns.length ? resp.columns : declared;
          return defaults;
        })
        .catch(function (e) {
          console.warn('property table columns:', e);
          defaults = declared;
          return defaults;
        });
    }
    function saveColumns() {
      try {
        window.localStorage.setItem(STORE_KEY, JSON.stringify(columns.map(function (c) {
          return c.decl ? { id: c.id } : { id: c.id, label: c.label, lang: VisotoApi.defaults().lang };
        })));
      } catch (e) { console.warn('localStorage unavailable:', e); }
    }
    function isDefault() {
      return !!defaults && columns.map(function (c) { return c.id; }).join('\n') ===
        defaults.map(function (c) { return c.id; }).join('\n');
    }

    // ---- state ----
    var rows = [];              // loaded entities, grouped
    var icons = {};
    var query = '', endpoint = ''; // the last load, for "Execute on endpoint"
    var total = 0;
    var loadedComplete = false; // the loaded rows are every match
    var wholeClass = false;     // … and nothing was filtered: they are the class
    var applied = '';           // signature of what the server already applied
    var searched = '';          // search term submitted to the server
    var busy = '', failure = '';
    var requestNo = 0;
    var requested = '';         // signature of the latest load
    var confirmed = {};         // selections as of the last filter change, by field
    var aborter = null;         // cancels the load under way
    var ungrouped = '';         // field currently shown one row per value
    var groupField = '';
    var builtOnce = false;

    var table = new Tabulator(part('table'), {
      layout: 'fitColumns',
      renderHorizontal: 'basic',
      movableColumns: true,
      headerSortElement: CELLS.headerSortElement,
      pagination: 'local',
      paginationSize: 10,
      paginationSizeSelector: [10, 50, 100],
      paginationCounter: 'rows',
      langs: CELLS.paginationLangs(),
      // Blank until the first load is done: the status bar says what is going on.
      placeholder: CELLS.placeholder(function () { return builtOnce; }),
      columns: [],
      data: []
    });
    window.visotoTables = window.visotoTables || {};
    window.visotoTables[CFG.id] = table;

    // ---- cells ----
    function keyFormatter(cell) {
      var b = (cell.getValue() || [])[0];
      if (!b) return '';
      // A real <img>: bookmarks.js reads the icon of a dragged resource from it.
      var img = icons[b.Value]
        ? '<img src="' + CELLS.escapeHtml(icons[b.Value]) + '" width="24" height="24" alt="" class="me-2 align-middle">' : '';
      return img + CELLS.renderBinding(b);
    }
    function valuesFormatter(cell) {
      return (cell.getValue() || []).map(CELLS.renderBinding).join('<br>');
    }
    function tooltip(e, cell) {
      var el = cell.getElement();
      return el.scrollHeight > el.clientHeight + 1 ? MODEL.cellText(cell.getValue()) : '';
    }

    function definition(col) {
      var isKey = col.field === KEY;
      var decl = col.decl || {};
      col.spec = FACETS.resolveColumn({
        name: col.field, label: col.label, tip: decl.tip || (col.decl ? '' : curie(col.id || '')),
        filter: isKey ? 'text' : (decl.filter || 'auto'), type: isKey ? 'string' : (decl.type || '')
      }, MODEL.probe(rows, col.field));
      // Nothing loaded to infer from yet: leave the type open.
      var empty = !MODEL.probe(rows, col.field).sample;
      col.type = empty && !decl.type ? '' : col.spec.type;
      // A generic seed column says nothing on a class without such values. Only on
      // the default set: a column the user asked for is shown even when empty.
      col.hidden = !isKey && empty && wholeClass && isDefault();
      return {
        title: col.label,
        field: col.field,
        visible: !col.hidden,
        minWidth: 120,
        width: /^\d+$/.test(decl.width || '') ? Number(decl.width) : (decl.width || undefined),
        widthGrow: isKey ? 2 : 1,
        formatter: isKey ? keyFormatter : valuesFormatter,
        variableHeight: true,
        cssClass: 'vs-cell-wrap',
        tooltip: tooltip,
        sorter: MODEL.compareCells,
        accessorDownload: MODEL.cellText,
        titleFormatter: FACETS.headerFormatter(col.spec, {
          tableId: CFG.id,
          localValues: function () {
            return wholeClass ? MODEL.facetValues(rows, col.field, col.spec.type) : false;
          },
          valuesURL: function () {
            return VisotoApi.url(routeURL('/values'), { iri: CFG.iri, col: col.id });
          },
          onChange: filtersChanged
        })
      };
    }
    var keyColumn = { field: KEY, label: CFG.keyLabel };

    function dropMenu(field) {
      document.querySelectorAll('.vs-facet-menu').forEach(function (m) {
        if (m.dataset.facetMenu === CFG.id + ':' + field) m.remove();
      });
    }
    function rebuildColumns() {
      // setColumns renders every header anew, and with it every filter control, so
      // the selections are carried over by field.
      var kept = selections();
      var sorters = builtOnce ? table.getSorters().map(function (s) { return { column: s.field, dir: s.dir }; }) : [];
      var fields = [KEY].concat(columns.map(function (c) { return c.field; }));
      controls().forEach(function (w) { if (fields.indexOf(w.dataset.var) === -1) dropMenu(w.dataset.var); });
      table.setColumns([definition(keyColumn)].concat(columns.map(definition)));
      controls().forEach(function (w) { if (kept[w.dataset.var]) restore(w, kept[w.dataset.var]); });
      sorters = sorters.filter(function (s) { return fields.indexOf(s.column) !== -1; });
      table.setSort(sorters.length ? sorters : [{ column: KEY, dir: 'asc' }]);
      builtOnce = true;
      fillGroupMenu();
    }

    // ---- filters ----
    function routeURL(suffix) { return '/api/property-table/' + encodeURIComponent(CFG.id) + (suffix || ''); }
    function controls() {
      return Array.prototype.slice.call(document.querySelectorAll('.vs-facet')).filter(function (w) {
        return w.dataset.facetTable === CFG.id;
      });
    }
    function selections() {
      var out = {};
      controls().forEach(function (w) {
        var sel = FACETS.readSelection(w);
        if (FACETS.isActive(sel)) out[sel.name] = sel;
      });
      return out;
    }
    function restore(wrap, sel) {
      if (wrap.dataset.control !== sel.control) return;
      if (sel.control === 'range') {
        wrap.querySelector('.vs-min').value = sel.min;
        wrap.querySelector('.vs-max').value = sel.max;
      } else if (sel.control === 'text') {
        wrap.querySelector('.vs-text').value = sel.term;
      } else {
        // The option list may still be loading; tick its boxes when they arrive.
        var tick = function () {
          var all = true;
          sel.values.forEach(function (v) {
            var box = Array.prototype.filter.call(wrap.querySelectorAll('.vs-check'),
              function (chk) { return chk.value === v; })[0];
            if (box) box.checked = true; else all = false;
          });
          return all;
        };
        if (!tick()) {
          var observer = new MutationObserver(function () { if (tick()) observer.disconnect(); });
          observer.observe(wrap, { childList: true, subtree: true });
        }
      }
      var none = wrap.querySelector('.vs-novalue');
      if (none) none.checked = !!sel.noValue;
      if (wrap._syncActive) wrap._syncActive();
    }
    function term() { return searchEl.value.trim(); }
    // The filters entered so far, without one that is still being typed.
    function committed() {
      var out = {};
      [KEY].concat(columns.map(function (c) { return c.field; })).forEach(function (f) {
        if (confirmed[f]) out[f] = confirmed[f];
      });
      return out;
    }
    function signature(sels, q) { return JSON.stringify([sels, q]); }

    function applyLocal() {
      // What the server applies is not filtered here as well: that would lose matches
      // the browser cannot see (a label in another language), and previewing a column
      // filter on a sample would mostly empty the table under the user's cursor.
      var sels = wholeClass ? selections() : {};
      var q = wholeClass || term() !== searched ? term().toLowerCase() : '';
      var names = Object.keys(sels);
      if (!names.length && !q) {
        table.clearFilter();
      } else {
        table.setFilter(function (row) {
          if (q && !Object.keys(row).some(function (f) {
            return MODEL.cellText(row[f]).toLowerCase().indexOf(q) !== -1;
          })) return false;
          return names.every(function (f) {
            var values = row[f] || [];
            if (!values.length) return FACETS.matchesLocally(sels[f], null);
            return values.some(function (b) { return FACETS.matchesLocally(sels[f], b); });
          });
        });
      }
      renderStatus();
    }
    var filterTimer;
    function filtersChanged() {
      confirmed = selections();
      applyLocal();
      clearTimeout(filterTimer);
      if (wholeClass) return;
      filterTimer = setTimeout(function () {
        // Enter and then leaving the field report the same filter twice.
        if (signature(committed(), searched) !== requested) load();
      }, 400);
    }

    // ---- loading ----
    function load() {
      clearTimeout(filterTimer);
      var sels = committed();
      var q = searched;
      var local = wholeClass; // filters stay in the browser; fetch the class itself
      var params = MODEL.params(columns, local ? {} : sels, local ? '' : q);
      params.iri = CFG.iri;
      if (CFG.max) params.max = CFG.max;
      var no = ++requestNo;
      if (aborter) aborter.abort();
      aborter = new AbortController();
      requested = signature(sels, q);
      var shown = columns.slice();
      busy = local || (!q && !Object.keys(sels).length)
        ? vsT('js.table.loading', 'Loading…')
        : vsTf('js.table.searchingAllOnServer', 'Searching all {total} on the server…', { total: total.toLocaleString() });
      failure = '';
      renderStatus();
      return fetch(VisotoApi.url(routeURL(), params), FACETS.fetchOptions({ headers: { Accept: 'application/json' }, signal: aborter.signal }))
        .then(function (r) {
          if (!r.ok) throw vsHttpError(r.status);
          return r.json();
        })
        .then(function (resp) {
          if (no !== requestNo) return; // a newer request is on its way
          busy = '';
          if (resp.query) { query = resp.query; endpoint = resp.endpoint || ''; }
          if (resp.error) throw new Error(resp.error);
          var unfiltered = local || (!q && !Object.keys(sels).length);
          rows = MODEL.toRows(resp.table, shown.map(function (c) { return c.field; }));
          Object.assign(icons, resp.icons || {});
          loadedComplete = resp.complete;
          if (unfiltered) { total = resp.total; wholeClass = resp.complete; }
          applied = unfiltered ? '' : signature(sels, q);
          // Columns keep their control unless this load is the first to show them.
          if (shown.some(function (c) { return !c.spec; }) || !builtOnce) rebuildColumns();
          return show().then(applyLocal);
        })
        .catch(function (e) {
          if (no !== requestNo) return;
          console.warn('property table:', e);
          busy = '';
          requested = ''; // entering the same filter again retries
          failure = vsT('js.table.failedToLoad', 'Failed to load data.') + ' ' + e.message;
          // The columns must exist even then, or there is no way to change them back.
          if (!builtOnce) rebuildColumns();
          renderStatus();
        });
    }

    // ---- ungrouping: one row per value of the column sorted or grouped by ----
    function wantedUngroup() {
      if (groupField) return groupField;
      var s = table.getSorters()[0];
      return s && MODEL.hasMulti(rows, s.field) ? s.field : '';
    }
    function show() {
      ungrouped = wantedUngroup();
      return table.replaceData(MODEL.ungroup(rows, ungrouped));
    }
    table.on('dataSorted', function () {
      if (!builtOnce || wantedUngroup() === ungrouped) return;
      // Outside the sort pass that reported the change: replaceData sorts again.
      setTimeout(function () {
        if (wantedUngroup() !== ungrouped) show().then(renderStatus);
      }, 0);
    });

    // ---- status bar ----
    function renderStatus() {
      var active = Object.keys(selections()).length > 0 || !!term();
      var n = rows.length.toLocaleString();
      var message;
      if (busy || failure) message = busy || failure;
      else if (applied) {
        message = loadedComplete
          ? vsTf('js.table.showingAllMatches', 'Showing all {n} full-class matches.', { n: n })
          : vsTf('js.table.showingFirstMatches',
              'Showing the first {n} full-class matches — narrow the facets to see them all.', { n: n });
      } else if (!wholeClass) {
        message = vsTf('js.property.showingOf',
          'Showing {n} of {total} — filter a column, or press Enter in the search box to search them all.',
          { n: n, total: total.toLocaleString() });
      } else message = active ? vsT('js.table.filtered', 'Filtered.') : '';
      var col = [keyColumn].concat(columns).filter(function (c) { return c.field === ungrouped; })[0];
      if (!busy && !failure && col && MODEL.hasMulti(rows, ungrouped)) {
        message += (message ? ' ' : '') + vsTf('js.property.ungrouped', 'One row per value of “{column}”.', { column: col.label });
      }
      statusEl.classList.toggle('d-none', !message);
      statusEl.classList.toggle('vs-ws-busy', !!busy);
      statusEl.classList.toggle('alert-danger', !!failure);
      statusEl.classList.toggle('alert-info', !failure);
      statusTextEl.textContent = message;
      resetEl.classList.toggle('d-none', !active);
      searchAllEl.classList.toggle('d-none', wholeClass || !term() || term() === searched);
    }

    // ---- search box ----
    function searchAll() {
      if (wholeClass || term() === searched) return;
      searched = term();
      load();
    }
    var typing;
    searchEl.addEventListener('input', function () {
      clearTimeout(typing);
      typing = setTimeout(function () {
        if (!term() && searched) searchAll(); // emptied: back to the unsearched set
        else applyLocal();
      }, 150);
    });
    searchEl.addEventListener('keydown', function (e) {
      if (e.key === 'Enter') { e.preventDefault(); clearTimeout(typing); applyLocal(); searchAll(); }
    });
    searchAllEl.addEventListener('click', searchAll);
    resetEl.addEventListener('click', function () {
      searchEl.value = '';
      searched = '';
      controls().forEach(FACETS.clearControl);
      confirmed = {};
      if (applied || !wholeClass) load(); else applyLocal();
    });

    // ---- group by ----
    function fillGroupMenu() {
      while (groupEl.options.length > 1) groupEl.remove(1);
      columns.forEach(function (c) { if (!c.hidden) groupEl.add(new Option(c.label, c.field)); });
      if (!columns.some(function (c) { return c.field === groupField; }) && groupField) setGroup('');
      groupEl.value = groupField;
    }
    function setGroup(field) {
      groupField = field;
      table.setGroupBy(field ? function (row) { return MODEL.cellText(row[field]); } : false);
    }
    groupEl.addEventListener('change', function () {
      setGroup(groupEl.value);
      show().then(renderStatus);
    });

    // ---- menu ----
    root.addEventListener('click', function (e) {
      var item = e.target.closest('[data-property-action]');
      if (!item || !root.contains(item)) return;
      e.preventDefault();
      var action = item.dataset.propertyAction;
      var name = CFG.title || CFG.id;
      if (action === 'columns') picker.open();
      else if (action === 'csv') table.download('csv', name + '.csv', { bom: true });
      else if (action === 'json') {
        // Values stay lists in JSON; the spreadsheet formats join them.
        table.download(function (list, options, setFile) {
          var shown = [keyColumn].concat(columns);
          setFile(JSON.stringify(table.getData('active').map(function (row) {
            var out = {};
            shown.forEach(function (c) { out[c.label] = (row[c.field] || []).map(function (b) { return b.Value; }); });
            return out;
          }), null, 2), 'application/json');
        }, name + '.json');
      } else if (action === 'xlsx') {
        CELLS.withXLSX(table, function () {
          table.download('xlsx', name + '.xlsx', { sheetName: name.replace(/[\\/?*[\]:]/g, ' ').slice(0, 31) });
        });
      } else if (action === 'endpoint' && query) {
        window.open('https://yasgui.triply.cc/#query=' + encodeURIComponent(query) +
          '&endpoint=' + encodeURIComponent(endpoint), '_blank');
      }
    });
    table.on('columnMoved', function () {
      var order = table.getColumns().map(function (c) { return c.getField(); });
      columns.sort(function (a, b) { return order.indexOf(a.field) - order.indexOf(b.field); });
      saveColumns();
    });
    table.on('renderComplete', function () {
      if (window.lucide) lucide.createIcons();
      root.querySelectorAll('.tabulator-cell.vs-cell-wrap').forEach(function (el) {
        el.classList.toggle('vs-clipped', el.scrollHeight > el.clientHeight + 1);
      });
    });

    // ---- column picker ----
    var picker = createPicker(part('picker'), {
      url: function (params) {
        params.iri = CFG.iri;
        params.src = null; // the answer does not depend on the page
        return VisotoApi.url(routeURL('/properties'), params);
      },
      fetchOptions: FACETS.fetchOptions,
      curie: curie,
      // With CFG.auto they are only the fallback; the picker lists real properties.
      declared: CFG.auto ? [] : declared,
      current: function () { return columns; },
      isDefault: isDefault,
      defaults: loadDefaults,
      apply: function (picked) { // [{id, label}] in display order
        var before = columns;
        var filtered = selections();
        columns = picked.map(function (p) {
          return before.filter(function (c) { return c.id === p.id; })[0] || makeColumn(p.id, p.label);
        });
        if (isDefault()) { try { localStorage.removeItem(STORE_KEY); } catch (e) { /* nothing saved */ } }
        else saveColumns();
        var added = columns.some(function (c) { return before.indexOf(c) === -1; });
        var unfiltered = before.some(function (c) { return columns.indexOf(c) === -1 && filtered[c.field]; });
        if (!added) rebuildColumns();
        else before.forEach(function (c) { if (columns.indexOf(c) === -1) dropMenu(c.field); });
        // A removed column only needs new rows if it was filtering or searched.
        if (added || (!wholeClass && (unfiltered || searched))) load();
        else show().then(applyLocal);
      }
    });

    var tableBuilt = new Promise(function (resolve) { table.on('tableBuilt', resolve); });
    busy = vsT('js.table.loading', 'Loading…');
    renderStatus();
    Promise.all([loadColumns(), tableBuilt]).then(load);
  }

  // The "Add or remove columns" dialog. It knows property lists and check boxes;
  // what a column does is the table's business (ctx.apply).
  function createPicker(modal, ctx) {
    function part(name) { return modal.querySelector('[data-picker-part="' + name + '"]'); }
    var list = part('list'), filterEl = part('filter'), scanEl = part('scan');
    var chosen = {};   // id → label, in the order picked
    var full = false;
    var loaded = false;

    function node(tag, cls, text) {
      var n = document.createElement(tag);
      if (cls) n.className = cls;
      if (text !== undefined) n.textContent = text;
      return n;
    }

    // One property. parent is the { id, label } of the link it was reached over.
    function row(p, sampled, parent) {
      var id = parent ? parent.id + '>' + p.iri : p.iri;
      var label = parent ? parent.label + ' / ' + p.label : p.label;
      var wrap = node('div', 'vs-picker-item');
      wrap.dataset.search = (label + ' ' + ctx.curie(id)).toLowerCase();
      var line = node('div', 'd-flex align-items-center gap-2 py-1');
      line.appendChild(checkbox(id, label, p.label, ctx.curie(p.iri)));
      if (sampled) {
        var share = Math.round(100 * p.subjects / sampled);
        var cover = node('span', 'text-secondary small ms-auto text-nowrap', share < 1 ? '< 1 %' : share + ' %');
        cover.title = vsT('js.property.coverage', 'Share of entries that have this property');
        line.appendChild(cover);
      }
      if (p.links && !parent) line.appendChild(expander(wrap, { id: id, label: label }));
      wrap.appendChild(line);
      return wrap;
    }
    function checkbox(id, label, shown, hint) {
      var lab = node('label', 'form-check mb-0 text-truncate');
      var box = node('input', 'form-check-input');
      box.type = 'checkbox';
      box.checked = Object.prototype.hasOwnProperty.call(chosen, id);
      box.dataset.columnId = id;
      box.addEventListener('change', function () {
        if (box.checked) chosen[id] = label; else delete chosen[id];
      });
      lab.appendChild(box);
      lab.appendChild(node('span', 'form-check-label', shown));
      if (hint && hint !== shown) lab.appendChild(node('span', 'text-secondary small ms-2', hint));
      lab.title = hint || shown;
      return lab;
    }
    function expander(wrap, parent) {
      var btn = node('button', 'btn btn-sm btn-ghost-secondary text-nowrap', vsT('js.property.linked', 'Linked properties'));
      btn.type = 'button';
      btn.setAttribute('aria-expanded', 'false');
      var children;
      btn.addEventListener('click', function () {
        if (!children) {
          children = node('div', 'ms-4 ps-2 border-start');
          wrap.appendChild(children);
          fill(children, { via: parent.id }, parent);
        } else children.hidden = !children.hidden;
        btn.setAttribute('aria-expanded', String(!children.hidden));
      });
      return btn;
    }
    function fill(host, params, parent) {
      if (full) params.full = '1';
      host.replaceChildren(node('div', 'text-secondary small py-2', vsT('js.table.loading', 'Loading…')));
      return fetch(ctx.url(params), ctx.fetchOptions({ headers: { Accept: 'application/json' } }))
        .then(function (r) { if (!r.ok) throw vsHttpError(r.status); return r.json(); })
        .then(function (resp) {
          if (resp.error) throw new Error(resp.error);
          host.replaceChildren();
          resp.properties.forEach(function (p) { host.appendChild(row(p, resp.sampled, parent)); });
          if (!resp.properties.length) host.appendChild(node('div', 'text-secondary small py-2', vsT('js.property.none', 'No properties')));
          narrow();
          return true;
        })
        .catch(function (e) {
          console.warn('property picker:', e);
          host.replaceChildren(node('div', 'text-danger small py-2', vsT('js.table.failedToLoad', 'Failed to load data.') + ' ' + e.message));
          return false;
        });
    }
    // The page's own columns and any chosen one the sample below does not list.
    function fillCurrent() {
      var host = part('current');
      host.replaceChildren();
      var seen = {};
      ctx.declared.concat(ctx.current()).forEach(function (c) {
        if (seen[c.id]) return;
        seen[c.id] = true;
        var wrap = node('div', 'vs-picker-item py-1');
        wrap.dataset.search = c.label.toLowerCase();
        wrap.appendChild(checkbox(c.id, c.label, c.label, c.decl ? c.decl.tip : ctx.curie(c.id)));
        host.appendChild(wrap);
      });
    }
    function narrow() {
      var q = filterEl.value.trim().toLowerCase();
      modal.querySelectorAll('.vs-picker-item').forEach(function (item) {
        var hit = !q || item.dataset.search.indexOf(q) !== -1 ||
          Array.prototype.some.call(item.querySelectorAll('.vs-picker-item'), function (c) {
            return c.dataset.search.indexOf(q) !== -1;
          });
        item.classList.toggle('d-none', !hit);
      });
    }
    filterEl.addEventListener('input', narrow);
    // One property can be listed twice (in use, and in the sample): keep them equal.
    modal.addEventListener('change', function (e) {
      if (!e.target.dataset.columnId) return;
      modal.querySelectorAll('[data-column-id]').forEach(function (box) {
        box.checked = Object.prototype.hasOwnProperty.call(chosen, box.dataset.columnId);
      });
    });
    scanEl.addEventListener('click', function () {
      full = true;
      scanEl.disabled = true;
      fill(list, {}).then(function (ok) {
        scanEl.classList.toggle('d-none', ok);
        scanEl.disabled = false;
        full = ok; // after a timeout the sample is still what expanding should use
      });
    });
    function pickedColumns() {
      return Object.keys(chosen).map(function (id) { return { id: id, label: chosen[id] }; });
    }
    part('apply').addEventListener('click', function () {
      tabler.Modal.getOrCreateInstance(modal).hide();
      ctx.apply(pickedColumns());
    });
    part('defaults').addEventListener('click', function () {
      tabler.Modal.getOrCreateInstance(modal).hide();
      ctx.defaults().then(ctx.apply);
    });

    return {
      open: function () {
        // Out of the card, whose stacking context would hide it behind the backdrop.
        if (modal.parentNode !== document.body) document.body.appendChild(modal);
        chosen = {};
        ctx.current().forEach(function (c) { chosen[c.id] = c.label; });
        filterEl.value = '';
        fillCurrent();
        part('defaults').classList.toggle('d-none', ctx.isDefault());
        if (!loaded) fill(list, {}).then(function (ok) { loaded = ok; });
        else {
          modal.querySelectorAll('[data-column-id]').forEach(function (box) {
            box.checked = Object.prototype.hasOwnProperty.call(chosen, box.dataset.columnId);
          });
          narrow();
        }
        tabler.Modal.getOrCreateInstance(modal).show();
      }
    };
  }

  function boot() {
    document.querySelectorAll('[data-property-table]').forEach(function (root) {
      if (root.__visotoPropertyTable) return;
      root.__visotoPropertyTable = true;
      init(root);
    });
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', boot);
  else boot();
})();
