/* Lab report generator — the local interface.
 *
 * Every rule lives in the Go package behind /api: the reference-band selection,
 * the boundary conditions, the append-only register, the signature. This file
 * reads the answers and draws them. It works nothing out for itself, so there
 * is no second copy of the flagging engine in JavaScript to drift out of step
 * with the one that is tested.
 *
 * Everything is built with createElement and textContent rather than innerHTML:
 * a patient's name, a result and a reference-range source are whatever somebody
 * typed, and they go into the page as text, never as markup. */
(function () {
  "use strict";

  /* ---------- helpers ---------- */

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }

  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
  function byId(id) { return document.getElementById(id); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message;
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
    if (message) window.scrollTo({ top: 0, behavior: "smooth" });
  }

  function api(method, path, body) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      var type = response.headers.get("Content-Type") || "";
      if (type.indexOf("application/json") < 0) {
        if (!response.ok) throw new Error("the tool returned " + response.status);
        return response.text();
      }
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error((payload && payload.error) || ("the tool returned " + response.status));
        return payload;
      });
    });
  }

  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  function count(container, entries) {
    clear(container);
    entries.forEach(function (entry) {
      var box = el("div", "c" + (entry.tone ? " " + entry.tone : ""));
      box.appendChild(el("div", "n", entry.n));
      box.appendChild(el("div", "l", entry.l));
      container.appendChild(box);
    });
  }

  /* ---------- state ---------- */

  var state = null;
  var rows = [];          // [{code: "HB", value: "", note: ""}]
  var rowNodes = [];      // the flag/range cells, kept so typing does not redraw the inputs
  var editing = null;     // the test being edited in the catalog
  var previewTimer = null;

  function testByCode(code) {
    if (!state) return null;
    for (var i = 0; i < state.tests.length; i++) {
      if (state.tests[i].code === code) return state.tests[i];
    }
    return null;
  }

  /* ---------- tabs ---------- */

  function showTab(name) {
    var buttons = document.querySelectorAll(".tabs button");
    for (var i = 0; i < buttons.length; i++) {
      buttons[i].setAttribute("aria-pressed", buttons[i].getAttribute("data-tab") === name ? "true" : "false");
    }
    ["entry", "reports", "catalog", "lab", "data"].forEach(function (key) {
      byId("panel-" + key).hidden = key !== name;
    });
  }

  /* ---------- result entry ---------- */

  function patientPayload() {
    var years = parseInt(byId("p-years").value, 10);
    var months = parseInt(byId("p-months").value, 10);
    var days = parseInt(byId("p-days").value, 10);
    var known = !isNaN(years) || !isNaN(months) || !isNaN(days);
    var ageDays = (isNaN(years) ? 0 : years) * state.ageUnits.year +
      (isNaN(months) ? 0 : months) * state.ageUnits.month +
      (isNaN(days) ? 0 : days);
    return {
      name: byId("p-name").value,
      ref: byId("p-ref").value,
      sex: byId("p-sex").value,
      ageDays: known ? ageDays : 0,
      ageKnown: known
    };
  }

  function draftPayload() {
    return {
      patient: patientPayload(),
      sampleType: byId("s-type").value,
      referrer: byId("p-referrer").value,
      collectedOn: byId("s-collected").value,
      collectedTime: byId("s-time").value,
      receivedOn: byId("s-received").value,
      reportedOn: byId("s-reported").value,
      results: rows.map(function (row) { return { testCode: row.code, value: row.value, note: row.note }; }),
      comment: byId("r-comment").value,
      amendsID: byId("amend-id").value,
      amendmentReason: byId("amend-why").value
    };
  }

  function addRow(code) {
    for (var i = 0; i < rows.length; i++) {
      if (rows[i].code === code) { flash(code + " is already on this report.", "bad"); return; }
    }
    rows.push({ code: code, value: "", note: "" });
    renderEntryRows();
  }

  function renderEntryRows() {
    var body = byId("entry-table").querySelector("tbody");
    clear(body);
    rowNodes = [];
    byId("entry-empty").hidden = rows.length > 0;
    byId("entry-table").parentNode.hidden = rows.length === 0;

    rows.forEach(function (row, index) {
      var test = testByCode(row.code) || { name: row.code, unit: "", code: row.code };
      var tr = el("tr");

      var name = el("td", "test");
      name.appendChild(el("span", "tname", test.name));
      name.appendChild(el("span", "tcode", test.code));
      tr.appendChild(name);

      var valueCell = el("td", "num");
      var input = el("input");
      input.type = "text";
      input.value = row.value;
      input.setAttribute("aria-label", "Result for " + test.name);
      input.addEventListener("input", function () { row.value = input.value; schedulePreview(); });
      valueCell.appendChild(input);
      tr.appendChild(valueCell);

      tr.appendChild(el("td", "unit", test.unit || ""));

      var flagCell = el("td", "flagcol");
      tr.appendChild(flagCell);

      var rangeCell = el("td", "range");
      tr.appendChild(rangeCell);

      var actions = el("td", "actions");
      var remove = el("button", "linkish", "Remove");
      remove.type = "button";
      remove.addEventListener("click", function () {
        rows.splice(index, 1);
        renderEntryRows();
        schedulePreview();
      });
      actions.appendChild(remove);
      tr.appendChild(actions);

      body.appendChild(tr);
      rowNodes.push({ tr: tr, flag: flagCell, range: rangeCell });
    });
    schedulePreview();
  }

  function schedulePreview() {
    if (previewTimer) window.clearTimeout(previewTimer);
    previewTimer = window.setTimeout(runPreview, 180);
  }

  function runPreview() {
    if (!rows.length) {
      count(byId("entry-counts"), []);
      clear(byId("entry-notes"));
      return;
    }
    api("POST", "/api/preview", draftPayload()).then(function (payload) {
      var byCode = {};
      payload.findings.forEach(function (finding) { byCode[finding.testCode] = finding; });

      rowNodes.forEach(function (node, index) {
        var finding = byCode[rows[index].code];
        clear(node.flag);
        clear(node.range);
        node.tr.removeAttribute("data-outcome");
        if (!finding) {
          node.range.appendChild(el("span", "src", "enter a result"));
          return;
        }
        node.tr.setAttribute("data-outcome", finding.outcome);
        if (finding.flag) node.flag.appendChild(el("span", "flag", finding.flag));
        node.range.appendChild(el("span", "rangetext", finding.rangeText));
        if (finding.rangeBand) node.range.appendChild(el("span", "band", finding.rangeBand));
        if (finding.why) node.range.appendChild(el("span", "src", finding.why));
      });

      var s = payload.summary;
      count(byId("entry-counts"), [
        { n: s.total, l: "results" },
        { n: s.high, l: "high", tone: s.high ? "red" : "grey" },
        { n: s.low, l: "low", tone: s.low ? "red" : "grey" },
        { n: s.normal, l: "normal", tone: s.normal ? "green" : "grey" },
        { n: s.noRange, l: "no range", tone: s.noRange ? "amber" : "grey" },
        { n: s.conflicts, l: "band conflict", tone: s.conflicts ? "amber" : "grey" }
      ]);

      var notes = byId("entry-notes");
      clear(notes);
      payload.notes.forEach(function (text) {
        notes.appendChild(el("p", "warnnote", text));
      });
    }).catch(fail);
  }

  function issue() {
    api("POST", "/api/report", draftPayload()).then(function (report) {
      flash("Report " + report.id + " issued and signed. Opening it for printing.", "ok");
      clearEntry();
      load();
      // The signature is base64url, so it needs no escaping in the query.
      window.open("/r/" + encodeURIComponent(report.id) + "?s=" + report.signature, "_blank", "noopener");
    }).catch(fail);
  }

  function clearEntry() {
    ["p-name", "p-ref", "p-years", "p-months", "p-days", "p-referrer", "s-time", "r-comment", "amend-id", "amend-why"]
      .forEach(function (id) { byId(id).value = ""; });
    byId("p-sex").value = "";
    rows = [];
    byId("amend-box").open = false;
    renderEntryRows();
  }

  function renderPickers() {
    var panels = byId("add-panel");
    clear(panels);
    panels.appendChild(new Option("…", ""));
    state.panels.forEach(function (panel) {
      panels.appendChild(new Option(panel.name + " (" + panel.tests.length + ")", panel.code));
    });

    var tests = byId("add-test");
    clear(tests);
    tests.appendChild(new Option("…", ""));
    state.tests.forEach(function (test) {
      var label = test.name + " · " + test.code;
      if (!test.qualitative && (!test.ranges || !test.ranges.length)) label += "  [no range]";
      tests.appendChild(new Option(label, test.code));
    });
  }

  /* ---------- reports ---------- */

  function renderReports() {
    var body = byId("reports-table").querySelector("tbody");
    clear(body);
    byId("reports-empty").hidden = state.reports.length > 0;

    state.reports.forEach(function (report) {
      var tr = el("tr");
      tr.appendChild(el("td", "mono", report.id));
      tr.appendChild(el("td", "small", report.issuedAt.replace("T", " ").slice(0, 16)));
      tr.appendChild(el("td", null, report.patient + (report.ref ? " · " + report.ref : "")));
      tr.appendChild(el("td", "small", report.referrer || "—"));
      tr.appendChild(el("td", "num", report.summary.total));

      var flags = el("td");
      if (report.summary.high) flags.appendChild(el("span", "chip red", report.summary.high + " high"));
      if (report.summary.low) flags.appendChild(el("span", "chip red", report.summary.low + " low"));
      if (report.summary.noRange) flags.appendChild(el("span", "chip amber", report.summary.noRange + " no range"));
      if (!report.summary.high && !report.summary.low && !report.summary.noRange) {
        flags.appendChild(el("span", "chip green", "none"));
      }
      tr.appendChild(flags);

      var status = el("td");
      if (report.amendedBy) {
        status.appendChild(el("span", "chip red", "amended by " + report.amendedBy));
      } else if (report.amendsID) {
        status.appendChild(el("span", "chip amber", "amends " + report.amendsID));
      } else {
        status.appendChild(el("span", "chip green", "current"));
      }
      tr.appendChild(status);

      var actions = el("td", "actions");
      var open = el("a", "linkish", "Open");
      open.href = report.link;
      open.target = "_blank";
      open.rel = "noopener";
      actions.appendChild(open);
      if (!report.amendedBy) {
        var amend = el("button", "linkish", "Amend");
        amend.type = "button";
        amend.addEventListener("click", function () { startAmendment(report); });
        actions.appendChild(amend);
      }
      tr.appendChild(actions);

      body.appendChild(tr);
    });

    count(byId("report-counts"), [
      { n: state.counts.reports, l: "reports issued" },
      { n: state.counts.amendments, l: "amendments", tone: state.counts.amendments ? "amber" : "grey" }
    ]);
  }

  function startAmendment(summary) {
    api("GET", "/api/report?id=" + encodeURIComponent(summary.id)).then(function (report) {
      byId("p-name").value = report.patient.name;
      byId("p-ref").value = report.patient.ref;
      byId("p-sex").value = report.patient.sex;
      if (report.patient.ageKnown) {
        var days = report.patient.ageDays;
        byId("p-years").value = Math.floor(days / state.ageUnits.year);
        byId("p-months").value = Math.floor((days % state.ageUnits.year) / state.ageUnits.month);
        byId("p-days").value = (days % state.ageUnits.year) % state.ageUnits.month;
      }
      byId("p-referrer").value = report.referrer;
      byId("s-type").value = report.sampleType;
      byId("s-collected").value = report.collectedOn;
      byId("s-time").value = report.collectedTime;
      byId("s-received").value = report.receivedOn;
      byId("s-reported").value = state.today;
      byId("r-comment").value = report.comment;
      byId("amend-id").value = report.id;
      byId("amend-why").value = "";
      byId("amend-box").open = true;

      rows = report.findings.map(function (finding) {
        return { code: finding.testCode, value: finding.value, note: "" };
      });
      renderEntryRows();
      showTab("entry");
      flash("Correcting " + report.id + ". Change the results that were wrong, say why in the reason box, then issue. " +
        report.id + " stays in the register exactly as it was issued.", "ok");
    }).catch(fail);
  }

  /* ---------- catalog ---------- */

  function renderCatalog() {
    var body = byId("catalog-table").querySelector("tbody");
    clear(body);
    var filter = byId("catalog-filter").value;
    var search = byId("catalog-search").value.trim().toLowerCase();

    state.tests.forEach(function (test) {
      var configured = test.ranges && test.ranges.length > 0;
      if (filter === "configured" && !configured) return;
      if (filter === "unconfigured" && (configured || test.qualitative)) return;
      if (search && (test.name + " " + test.code + " " + test.group).toLowerCase().indexOf(search) < 0) return;

      var tr = el("tr");
      tr.appendChild(el("td", "mono", test.code));
      tr.appendChild(el("td", null, test.name));
      tr.appendChild(el("td", "unit", test.unit || "—"));
      tr.appendChild(el("td", "small", test.group || "—"));

      var ranges = el("td", "range");
      if (test.qualitative) {
        ranges.appendChild(el("span", "chip green", "in words: " + (test.expected || "as found")));
      } else if (!configured) {
        ranges.appendChild(el("span", "chip amber", state.noRangeText));
      } else {
        test.ranges.forEach(function (band) {
          ranges.appendChild(el("span", "bandline", bandText(band)));
        });
      }
      tr.appendChild(ranges);

      var actions = el("td", "actions");
      var edit = el("button", "linkish", "Edit");
      edit.type = "button";
      edit.addEventListener("click", function () { loadTestIntoForm(test); });
      actions.appendChild(edit);
      var remove = el("button", "linkish", "Remove");
      remove.type = "button";
      remove.addEventListener("click", function () {
        if (!window.confirm("Remove " + test.code + " from the catalog? Reports already issued keep their own copy of everything they printed.")) return;
        api("DELETE", "/api/test?code=" + encodeURIComponent(test.code)).then(function () {
          flash(test.code + " removed from the catalog.", "ok");
          load();
        }).catch(fail);
      });
      actions.appendChild(remove);
      tr.appendChild(actions);

      body.appendChild(tr);
    });

    count(byId("catalog-counts"), [
      { n: state.counts.tests, l: "tests" },
      { n: state.counts.withRanges, l: "with a range", tone: state.counts.withRanges ? "green" : "grey" },
      { n: state.counts.withoutRange, l: state.noRangeText, tone: state.counts.withoutRange ? "amber" : "grey" },
      { n: state.counts.qualitative, l: "reported in words" }
    ]);
  }

  function bandText(band) {
    var limits;
    if (band.low.set && band.high.set) {
      limits = (band.low.inclusive ? "" : ">") + band.low.value + " – " + (band.high.inclusive ? "" : "<") + band.high.value;
    } else if (band.low.set) {
      limits = (band.low.inclusive ? "≥ " : "> ") + band.low.value;
    } else if (band.high.set) {
      limits = (band.high.inclusive ? "≤ " : "< ") + band.high.value;
    } else {
      limits = "—";
    }
    return limits + "  (" + band.sex + ", " + ageText(band.fromAgeDays) + "–" + (band.toAgeDays ? ageText(band.toAgeDays) : "over") + ")";
  }

  function ageText(days) {
    if (!days) return "0";
    if (days % state.ageUnits.year === 0) return (days / state.ageUnits.year) + "y";
    if (days % state.ageUnits.month === 0) return (days / state.ageUnits.month) + "m";
    return days + "d";
  }

  function blankTest() {
    return { code: "", name: "", unit: "", group: "", method: "", decimals: 1, qualitative: false, expected: "", note: "", ranges: [] };
  }

  function loadTestIntoForm(test) {
    editing = JSON.parse(JSON.stringify(test));
    byId("t-code").value = editing.code;
    byId("t-name").value = editing.name;
    byId("t-unit").value = editing.unit;
    byId("t-group").value = editing.group;
    byId("t-method").value = editing.method;
    byId("t-decimals").value = editing.decimals;
    byId("t-qual").value = editing.qualitative ? "yes" : "no";
    byId("t-expected").value = editing.expected;
    renderBands();
    byId("t-code").focus();
  }

  function renderBands() {
    var body = byId("bands-table").querySelector("tbody");
    clear(body);
    if (!editing) return;

    editing.ranges.forEach(function (band, index) {
      var tr = el("tr");

      var sexCell = el("td");
      var sex = el("select");
      [["any", "Any sex"], ["male", "Male"], ["female", "Female"]].forEach(function (pair) {
        sex.appendChild(new Option(pair[1], pair[0]));
      });
      sex.value = band.sex || "any";
      sex.addEventListener("change", function () { band.sex = sex.value; });
      sexCell.appendChild(sex);
      tr.appendChild(sexCell);

      tr.appendChild(ageCell(band, "fromAgeDays", "0"));
      tr.appendChild(ageCell(band, "toAgeDays", "and over"));
      tr.appendChild(limitCell(band.low, "lower"));
      tr.appendChild(limitCell(band.high, "upper"));

      tr.appendChild(textCell(band, "source", "analyser or kit insert, study"));
      tr.appendChild(textCell(band, "note", ""));

      var actions = el("td", "actions");
      var remove = el("button", "linkish", "Remove");
      remove.type = "button";
      remove.addEventListener("click", function () { editing.ranges.splice(index, 1); renderBands(); });
      actions.appendChild(remove);
      tr.appendChild(actions);

      body.appendChild(tr);
    });
  }

  function ageCell(band, key, placeholder) {
    var cell = el("td");
    var input = el("input", "age");
    input.type = "text";
    input.placeholder = placeholder;
    input.value = band[key] ? ageText(band[key]) : "";
    input.setAttribute("aria-label", key === "fromAgeDays" ? "Age band from" : "Age band to");
    input.addEventListener("change", function () {
      var parsed = parseAge(input.value);
      if (parsed === null) { flash("\"" + input.value + "\" is not an age. Write it as 0, 30d, 6m or 12y.", "bad"); return; }
      band[key] = parsed;
      input.value = parsed ? ageText(parsed) : "";
    });
    cell.appendChild(input);
    return cell;
  }

  // parseAge mirrors ParseAge in the Go package for the form's own feedback.
  // The import path and the saved value are both re-read by Go, which is where
  // the decision actually gets made.
  function parseAge(raw) {
    var s = String(raw).trim().toLowerCase();
    if (!s) return 0;
    var unit = 1;
    if (/y$/.test(s)) { unit = state.ageUnits.year; s = s.slice(0, -1); }
    else if (/m$/.test(s)) { unit = state.ageUnits.month; s = s.slice(0, -1); }
    else if (/d$/.test(s)) { unit = 1; s = s.slice(0, -1); }
    if (!/^\d+$/.test(s.trim())) return null;
    return parseInt(s.trim(), 10) * unit;
  }

  function limitCell(limit, which) {
    var cell = el("td", "limit");
    var input = el("input", "lim");
    input.type = "text";
    input.value = limit.set ? limit.value : "";
    input.placeholder = "—";
    input.setAttribute("aria-label", which + " limit");
    input.addEventListener("change", function () {
      var text = input.value.trim();
      limit.set = text !== "";
      limit.value = text;
    });
    cell.appendChild(input);

    var mode = el("select", "incl");
    mode.appendChild(new Option("inclusive", "yes"));
    mode.appendChild(new Option("exclusive", "no"));
    mode.value = limit.inclusive === false ? "no" : "yes";
    mode.setAttribute("aria-label", which + " limit inclusive or exclusive");
    mode.addEventListener("change", function () { limit.inclusive = mode.value === "yes"; });
    cell.appendChild(mode);
    return cell;
  }

  function textCell(band, key, placeholder) {
    var cell = el("td");
    var input = el("input");
    input.type = "text";
    input.placeholder = placeholder;
    input.value = band[key] || "";
    input.setAttribute("aria-label", key);
    input.addEventListener("input", function () { band[key] = input.value; });
    cell.appendChild(input);
    return cell;
  }

  function saveTest() {
    if (!editing) editing = blankTest();
    editing.code = byId("t-code").value;
    editing.name = byId("t-name").value;
    editing.unit = byId("t-unit").value;
    editing.group = byId("t-group").value;
    editing.method = byId("t-method").value;
    editing.decimals = parseInt(byId("t-decimals").value, 10) || 0;
    editing.qualitative = byId("t-qual").value === "yes";
    editing.expected = byId("t-expected").value;

    api("PUT", "/api/test", editing).then(function (saved) {
      flash(saved.code + " saved with " + saved.ranges.length + " reference band(s).", "ok");
      load();
    }).catch(fail);
  }

  /* ---------- laboratory details ---------- */

  function renderLab() {
    var l = state.lab;
    byId("l-name").value = l.name;
    byId("l-prefix").value = l.idPrefix;
    byId("l-address").value = l.address;
    byId("l-phone").value = l.phone;
    byId("l-email").value = l.email;
    byId("l-reglabel").value = l.registrationLabel;
    byId("l-regnum").value = l.registrationNumber;
    byId("l-path").value = l.pathologist;
    byId("l-quals").value = l.pathologistQuals;
    byId("l-pathreg").value = l.pathologistReg;
    byId("l-base").value = l.baseURL;
    byId("l-footer").value = l.footer;
  }

  function saveLab() {
    api("PUT", "/api/lab", {
      name: byId("l-name").value,
      idPrefix: byId("l-prefix").value,
      address: byId("l-address").value,
      phone: byId("l-phone").value,
      email: byId("l-email").value,
      registrationLabel: byId("l-reglabel").value,
      registrationNumber: byId("l-regnum").value,
      pathologist: byId("l-path").value,
      pathologistQuals: byId("l-quals").value,
      pathologistReg: byId("l-pathreg").value,
      baseURL: byId("l-base").value,
      footer: byId("l-footer").value
    }).then(function (fresh) {
      state = fresh;
      renderAll();
      flash("Laboratory details saved. Reports already issued keep the details they were issued with.", "ok");
    }).catch(fail);
  }

  /* ---------- data ---------- */

  function importCatalog() {
    var file = byId("import-file").files[0];
    if (!file) { flash("Choose a CSV file first.", "bad"); return; }
    if (!window.confirm("Replace the whole test catalog with this file? Reports already issued are untouched.")) return;

    file.text().then(function (text) {
      return fetch("/api/catalog.csv", { method: "POST", headers: { "Content-Type": "text/csv" }, body: text });
    }).then(function (response) {
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error(payload.error || ("the tool returned " + response.status));
        return payload;
      });
    }).then(function (payload) {
      var box = byId("import-result");
      clear(box);
      box.appendChild(el("p", "note", payload.tests + " tests imported: " + payload.withRanges +
        " with a reference range, " + payload.withoutRange + " with none configured."));
      if (payload.warnings.length) {
        var list = el("ul", "warnings");
        payload.warnings.forEach(function (warning) { list.appendChild(el("li", null, warning)); });
        box.appendChild(list);
      }
      flash("Catalog imported.", "ok");
      load();
    }).catch(fail);
  }

  /* ---------- wiring ---------- */

  function renderAll() {
    byId("key-print").textContent = "key " + state.keyFingerprint;
    byId("data-file").textContent = state.dataFile;
    byId("key-file").textContent = state.keyFile;
    byId("key-fingerprint").textContent = state.keyFingerprint;
    byId("norange-word").textContent = state.noRangeText;
    renderPickers();
    renderReports();
    renderCatalog();
    renderLab();
    renderEntryRows();
  }

  function load() {
    return api("GET", "/api/state").then(function (payload) {
      state = payload;
      renderAll();
      if (!byId("s-collected").value) byId("s-collected").value = state.today;
      if (!byId("s-reported").value) byId("s-reported").value = state.today;
      if (!state.lab.name) {
        flash("Start under Laboratory details: the name, the address and the address this instance is reachable at. A report cannot be issued without them.", "bad");
      }
    }).catch(fail);
  }

  function start() {
    var buttons = document.querySelectorAll(".tabs button");
    for (var i = 0; i < buttons.length; i++) {
      buttons[i].addEventListener("click", function (event) {
        showTab(event.currentTarget.getAttribute("data-tab"));
      });
    }

    byId("add-panel").addEventListener("change", function (event) {
      var code = event.target.value;
      if (!code) return;
      var panel = state.panels.filter(function (p) { return p.code === code; })[0];
      if (panel) panel.tests.forEach(function (test) {
        if (!rows.some(function (row) { return row.code === test; })) rows.push({ code: test, value: "", note: "" });
      });
      renderEntryRows();
      event.target.value = "";
    });

    byId("add-test").addEventListener("change", function (event) {
      if (!event.target.value) return;
      addRow(event.target.value);
      event.target.value = "";
    });

    ["p-sex", "p-years", "p-months", "p-days"].forEach(function (id) {
      byId(id).addEventListener("change", schedulePreview);
    });

    byId("issue").addEventListener("click", issue);
    byId("clear-entry").addEventListener("click", clearEntry);
    byId("catalog-filter").addEventListener("change", renderCatalog);
    byId("catalog-search").addEventListener("input", renderCatalog);
    byId("add-band").addEventListener("click", function () {
      if (!editing) editing = blankTest();
      editing.ranges.push({ sex: "any", fromAgeDays: 0, toAgeDays: 0, low: { set: false, value: "0", inclusive: true }, high: { set: false, value: "0", inclusive: true }, source: "", note: "" });
      renderBands();
    });
    byId("save-test").addEventListener("click", saveTest);
    byId("reset-test").addEventListener("click", function () { loadTestIntoForm(blankTest()); });
    byId("save-lab").addEventListener("click", saveLab);
    byId("dl-pubkey").addEventListener("click", function () { window.location.href = "/api/public-key.pem"; });
    byId("dl-catalog").addEventListener("click", function () { window.location.href = "/api/catalog.csv"; });
    byId("dl-register").addEventListener("click", function () { window.location.href = "/api/reports.csv"; });
    byId("do-import").addEventListener("click", importCatalog);

    load();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", start);
  } else {
    start();
  }
})();
