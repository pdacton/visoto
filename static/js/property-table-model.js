/*
  Data model of the propertyTable partial: everything that needs no DOM, so it is
  testable under node (tests/js/property-table-model.test.js).

  A row is one entity: { key: [binding], <field>: [binding, …], … }. Every cell
  is a LIST, because a property may have several values. The endpoint returns
  them flat (internal/proptable) and they are grouped here, in the browser.

  A column is { id, label, declared }. id is what ?col= carries: "@var" for a
  <sparql-column> of the page, "<property>" or "<property>><property>" for one the
  user picked (one hop to a linked entity).
*/
(function (root, factory) {
  var api = factory();
  if (typeof module === 'object' && module.exports) module.exports = api;
  else root.VisotoPropertyTable = api;
})(typeof self !== 'undefined' ? self : this, function () {
  'use strict';

  function text(binding) {
    return binding ? String(binding.DisplayText || binding.Value || '') : '';
  }

  function cellText(values) {
    return (values || []).map(text).join('; ');
  }

  // Group the flat wire table into rows. fields[i] is the row field that column
  // index i fills.
  function toRows(table, fields) {
    var terms = table.terms || [];
    var rows = (table.keys || []).map(function (k) {
      var row = { key: [terms[k]] };
      fields.forEach(function (f) { row[f] = []; });
      return row;
    });
    (table.cells || []).forEach(function (c) {
      if (rows[c[0]] && fields[c[1]]) rows[c[0]][fields[c[1]]].push(terms[c[2]]);
    });
    return rows;
  }

  function hasMulti(rows, field) {
    return rows.some(function (r) { return r[field] && r[field].length > 1; });
  }

  // Ungroup one column: an entity with several values there becomes one row per
  // value, so sorting or grouping by the column puts every value in its place.
  // All other columns keep their grouped cells. No field means no ungrouping.
  function ungroup(rows, field) {
    if (!field || !hasMulti(rows, field)) return rows;
    var out = [];
    rows.forEach(function (row) {
      if (!row[field] || row[field].length < 2) { out.push(row); return; }
      row[field].forEach(function (value) {
        var copy = Object.assign({}, row);
        copy[field] = [value];
        out.push(copy);
      });
    });
    return out;
  }

  // Number when the WHOLE text is one: parseFloat would order "12 Main St" as 12.
  function asNumber(s) {
    return s.trim() === '' ? NaN : Number(s);
  }

  function compareCells(a, b) {
    var x = text((a || [])[0]), y = text((b || [])[0]);
    var nx = asNumber(x), ny = asNumber(y);
    if (!isNaN(nx) && !isNaN(ny)) return nx - ny;
    return x.localeCompare(y);
  }

  // What resolveColumn (faceted-table.js) infers a column's type and filter from.
  var PROBE_DISTINCT_MAX = 201;
  function probe(rows, field) {
    var sample = null, bound = 0, distinct = 0, seen = Object.create(null);
    for (var i = 0; i < rows.length && distinct <= PROBE_DISTINCT_MAX; i++) {
      var values = rows[i][field] || [];
      for (var j = 0; j < values.length; j++) {
        var key = String(values[j].Value || '');
        if (!sample) sample = values[j];
        bound++;
        if (!seen[key]) { seen[key] = true; distinct++; }
      }
    }
    return { sample: sample, distinct: distinct, bound: bound };
  }

  // The option list of a checkbox filter, counted over entities.
  function facetValues(rows, field, type) {
    var byValue = Object.create(null), list = [];
    rows.forEach(function (row) {
      (row[field] || []).forEach(function (b) {
        var value = type === 'iri' ? String(b.Value || '') : text(b);
        if (!value) return;
        if (!byValue[value]) {
          byValue[value] = { value: value, label: text(b), count: 0 };
          list.push(byValue[value]);
        }
        byValue[value].count++;
      });
    });
    list.sort(function (a, b) { return b.count - a.count; });
    return list.slice(0, 500);
  }

  // The ?col=, ?f.… and ?q= params of one load. cols are { id, field, type };
  // selections is keyed by field ("key" for the entity column).
  function params(cols, selections, term) {
    var out = {
      col: cols.map(function (c) { return (c.type ? c.type + ' ' : '') + c.id; })
    };
    function add(name, sel) {
      if (!sel) return;
      out[name + '.as'] = sel.control;
      out[name + '.type'] = sel.type;
      if (sel.control === 'range') {
        if (sel.min) out[name + '.min'] = sel.min;
        if (sel.max) out[name + '.max'] = sel.max;
      } else if (sel.control === 'text') {
        if (sel.term) out[name] = sel.term;
      } else {
        out[name] = sel.values;
      }
      if (sel.control !== 'select' && sel.noValue) out[name + '.novalue'] = '1';
    }
    add('f.key', selections.key);
    cols.forEach(function (c, i) { add('f.' + i, selections[c.field]); });
    if (term) out.q = term;
    return out;
  }

  // The saved column ids, or null. Declared columns that left the template are
  // dropped, so an old choice cannot break the page.
  function readSaved(storage, key, declaredIds) {
    try {
      var saved = JSON.parse(storage.getItem(key));
      if (!Array.isArray(saved)) return null;
      return saved.filter(function (c) {
        return c && typeof c.id === 'string' && (c.id.charAt(0) !== '@' || declaredIds.indexOf(c.id) !== -1);
      });
    } catch (e) {
      return null;
    }
  }

  return {
    text: text, cellText: cellText, toRows: toRows, hasMulti: hasMulti, ungroup: ungroup,
    compareCells: compareCells, probe: probe, facetValues: facetValues, params: params, readSaved: readSaved
  };
});
