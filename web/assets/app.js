/* Payment-Gateway Settlement Reconciler: the page. All arithmetic is done by
   the local server in whole paise or centavos; this file only formats and
   draws. Every value from a file is placed with textContent, never as HTML. */
(function () {
  "use strict";

  var state = null, result = null, editing = null;
  var $ = function (id) { return document.getElementById(id); };

  function h(tag, attrs) {
    var el = document.createElement(tag);
    if (attrs) for (var k in attrs) {
      if (k === "text") el.textContent = attrs[k];
      else if (k === "class") el.className = attrs[k];
      else el.setAttribute(k, attrs[k]);
    }
    for (var i = 2; i < arguments.length; i++) {
      var c = arguments[i];
      if (c == null) continue;
      el.appendChild(typeof c === "string" ? document.createTextNode(c) : c);
    }
    return el;
  }
  function clear(el) { while (el.firstChild) el.removeChild(el.firstChild); return el; }

  // Integer minor units to text, without any floating-point step.
  function money(v, cur) {
    cur = cur || (result && result.result && result.result.currency) || "INR";
    var neg = v < 0; if (neg) v = -v;
    var whole = String(Math.floor(v / 100)), frac = String(v % 100).padStart(2, "0"), out = "";
    if (cur === "PHP") {
      while (whole.length > 3) { out = "," + whole.slice(-3) + out; whole = whole.slice(0, -3); }
    } else if (whole.length > 3) {
      out = "," + whole.slice(-3); whole = whole.slice(0, -3);
      while (whole.length > 2) { out = "," + whole.slice(-2) + out; whole = whole.slice(0, -2); }
    }
    return (neg ? "-" : "") + (cur === "PHP" ? "₱" : "₹") + whole + out + "." + frac;
  }

  function flash(text, level) {
    var f = $("flash"); f.hidden = !text; f.textContent = text || ""; f.setAttribute("data-level", level || "");
    if (text && level === "bad") f.scrollIntoView({ block: "nearest" });
  }

  function api(method, url, body, text) {
    var opts = { method: method, headers: {} };
    if (body !== undefined) {
      opts.body = text ? body : JSON.stringify(body);
      opts.headers["Content-Type"] = text ? "text/plain; charset=utf-8" : "application/json";
    }
    return fetch(url, opts).then(function (r) {
      return r.json().then(function (j) {
        if (!r.ok) throw new Error(j.error || ("request failed: " + r.status));
        return j;
      });
    });
  }

  function load() {
    return api("GET", "api/state").then(function (s) { state = s; return api("GET", "api/result"); })
      .then(function (r) { result = r; render(); })
      .catch(function (e) { flash("Could not reach the local server: " + e.message, "bad"); });
  }

  // ───────── tabs ─────────
  var tabs = document.querySelectorAll("[data-tab]");
  tabs.forEach(function (b) {
    b.addEventListener("click", function () {
      tabs.forEach(function (x) { x.setAttribute("aria-pressed", String(x === b)); $("panel-" + x.dataset.tab).hidden = x !== b; });
    });
  });

  function chip(level, text) { return h("span", { class: "chip " + (level || "ok"), text: text }); }

  function render() {
    $("data-file").textContent = state.dataFile;
    var cur = currentProfile();
    $("gw-now").textContent = cur ? "Gateway: " + cur.name + " (" + (cur.country === "PH" ? "Philippines, pesos" : "India, rupees") + ")" : "No gateway yet: add one under Gateway settings, then import files.";
    var draft = $("draft"), unc = cur ? cur.unconfirmed : [];
    draft.hidden = !cur || unc.length === 0;
    draft.textContent = unc.length ? "DRAFT: " + unc.length + " figure" + (unc.length > 1 ? "s" : "") + " in Gateway settings not yet confirmed (" + unc.join("; ") + "). Checks run, but results are only as good as those figures." : "";
    renderImports(); renderNeed(); renderOrders(); renderPayouts(); renderJournal(); renderSettings();
  }

  function currentProfile() {
    if (!state) return null;
    for (var i = 0; i < state.profiles.length; i++) if (state.profiles[i].name === state.current) return state.profiles[i];
    return null;
  }

  // ───────── import ─────────
  function renderImports() {
    ["orders", "settlement", "bank"].forEach(function (kind) {
      var box = clear(document.querySelector('[data-state="' + kind + '"]')), imp = state.imports[kind];
      if (!imp) { box.appendChild(h("p", { class: "empty", text: "Nothing imported yet." })); return; }
      box.appendChild(h("p", { class: "ok-line" }, chip("ok", "imported"), " " + (imp.fileName || "file") + " · " + imp.rows + " rows · " +
        (imp.unit === "minor" ? "whole paise/centavos" : "rupees/pesos") + " · " + (imp.dateOrder === "mdy" ? "month first" : "day first") + " · " + imp.importedAt));
      if (imp.columns.length) {
        var dl = h("dl", { class: "cols-used" });
        imp.columns.forEach(function (c) { dl.appendChild(h("dt", { text: c.field })); dl.appendChild(h("dd", { text: '"' + c.heading + '"' })); });
        box.appendChild(h("details", null, h("summary", { text: "Columns read (" + imp.columns.length + ")" }), dl));
      }
    });
  }

  document.querySelectorAll("[data-import]").forEach(function (b) {
    b.addEventListener("click", function () {
      var kind = b.dataset.import, file = $("f-" + kind).files[0];
      if (!file) { flash("Choose a CSV file first.", "bad"); return; }
      file.text().then(function (text) {
        var q = "api/import?kind=" + kind + "&unit=" + $("u-" + kind).value + "&dates=" + $("d-" + kind).value + "&name=" + encodeURIComponent(file.name);
        return api("POST", q, text, true);
      }).then(function () { flash("Imported " + file.name + ".", "ok"); $("f-" + kind).value = ""; return load(); })
        .catch(function (e) { flash(e.message, "bad"); });
    });
  });
  document.querySelectorAll("[data-clear]").forEach(function (b) {
    b.addEventListener("click", function () {
      api("DELETE", "api/import?kind=" + b.dataset.clear).then(load).then(function () { flash("Cleared.", "ok"); }).catch(function (e) { flash(e.message, "bad"); });
    });
  });
  $("clear-all").addEventListener("click", function () {
    if (!window.confirm("Clear all three imported files? Your gateway settings stay.")) return;
    api("DELETE", "api/import?kind=all").then(load).then(function () { flash("All imported files cleared.", "ok"); }).catch(function (e) { flash(e.message, "bad"); });
  });

  function renderNeed() {
    document.querySelectorAll("[data-need]").forEach(function (el) {
      clear(el);
      if (result.ready) return;
      if (result.error) el.appendChild(h("p", { class: "flash", "data-level": "bad", text: result.error + " Re-import that file under Import files." }));
      else el.appendChild(h("p", { class: "empty", text: "Still needed: " + result.need.join(", ") + "." }));
    });
    document.querySelectorAll("[data-warnings]").forEach(function (el) {
      clear(el);
      if (!result.ready) return;
      result.result.warnings.forEach(function (w) { el.appendChild(h("p", { class: "note warnline", text: w })); });
    });
  }

  // ───────── orders ─────────
  var LEVEL_LABEL = { bad: "money at risk", warn: "query", info: "note", ok: "fine" };

  function renderOrders() {
    var tbody = clear(document.querySelector("#orders-table tbody")), counts = clear($("order-counts")), empty = $("orders-empty");
    var unmatched = clear($("unmatched"));
    if (!result.ready) { empty.hidden = true; return; }
    var r = result.result;
    Object.keys(r.counts).sort().forEach(function (k) {
      counts.appendChild(h("div", { class: "c" }, h("div", { class: "n", text: String(r.counts[k]) }), h("div", { class: "l", text: k })));
    });
    if (r.shortfall > 0) counts.appendChild(h("div", { class: "c red" }, h("div", { class: "n", text: money(r.shortfall) }), h("div", { class: "l", text: "at risk in total: short-settled or refunded beyond what was captured" })));
    var filter = $("order-filter").value, q = $("order-search").value.trim().toLowerCase(), shown = 0;
    r.orders.forEach(function (o) {
      if (filter === "attention" && o.level !== "bad" && o.level !== "warn") return;
      if (q && o.id.toLowerCase().indexOf(q) < 0) return;
      shown++;
      var findings = h("ul", { class: "findings" });
      o.flags.forEach(function (f) { findings.appendChild(h("li", { class: f.level }, h("span", { class: "lvl", text: LEVEL_LABEL[f.level] + ": " }), f.text)); });
      var meta = o.date + (o.method ? " · " + o.method : "") + (o.statusText ? " · shop: " + o.statusText : "") + (o.batches.length ? " · payout " + o.batches.join(", ") : "");
      tbody.appendChild(h("tr", { class: "lvl-" + o.level },
        h("td", { "data-label": "Order" }, h("strong", { text: o.id }), h("span", { class: "sub2", text: meta })),
        h("td", { "data-label": "Status" }, chip(o.level, o.status)),
        h("td", { class: "num", "data-label": "Order amount" }, money(o.amount)),
        h("td", { class: "num", "data-label": "Captured" }, money(o.captured)),
        h("td", { class: "num", "data-label": "Fee + tax" }, money(o.fees + o.tax)),
        h("td", { class: "num", "data-label": "Refunds" }, money(o.refunded)),
        h("td", { class: "num", "data-label": "Net received" }, money(o.netReceived)),
        h("td", { class: "num", "data-label": "Short by" }, o.shortfall > 0 ? money(o.shortfall) : "–")));
      if (o.flags.length) tbody.appendChild(h("tr", { class: "flagrow" }, h("td", { colspan: "8" }, findings)));
    });
    empty.hidden = shown > 0;
    empty.textContent = filter === "attention" ? "No order needs attention under the rules shown. Switch to All orders to see every one, and read the notes above." : "No orders match.";
    if (!r.unmatched.length) unmatched.appendChild(h("p", { class: "empty", text: "Every settlement line is tied to an order or is a payout-level adjustment." }));
    r.unmatched.forEach(function (u) {
      var ul = h("ul", { class: "findings" });
      u.flags.forEach(function (f) { ul.appendChild(h("li", { class: f.level }, h("span", { class: "lvl", text: LEVEL_LABEL[f.level] + ": " }), f.text)); });
      unmatched.appendChild(h("div", { class: "linecard lvl-" + u.level },
        h("p", null, chip(u.level, u.type), " report line " + u.line + " · " + (u.orderId || u.paymentId || "no ID") + " · gross " + money(u.gross) + " · net " + money(u.net)), ul));
    });
  }
  $("order-filter").addEventListener("change", renderOrders);
  $("order-search").addEventListener("input", renderOrders);

  // ───────── payouts ─────────
  function kv(label, value, cls) { return h("div", { class: "kv" + (cls ? " " + cls : "") }, h("span", { class: "k", text: label }), h("span", { class: "v", text: value })); }

  function renderPayouts() {
    var box = clear($("batches")), held = clear($("held"));
    if (!result.ready) return;
    var r = result.result;
    if (!r.batches.length) box.appendChild(h("p", { class: "empty", text: "No settled lines in the report, so no payouts." }));
    r.batches.forEach(function (b) {
      var grid = h("div", { class: "kvs" },
        kv("Customer payments", money(b.payments)), kv("Refunds", "−" + money(b.refunds)),
        kv("Chargebacks", "−" + money(b.chargebacks - b.reversals)), kv("Adjustments", money(b.adjustments)),
        kv("Fees (MDR)", "−" + money(b.fees)), kv(r.country === "PH" ? "VAT on fees" : "GST on fees", "−" + money(b.tax)),
        kv("Withheld", "−" + money(b.withholding)), kv("Net per report", money(b.net), "total"));
      if (b.unexplained !== 0) grid.appendChild(kv("Not explained by the lines", money(b.unexplained), "bad"));
      var card = h("div", { class: "batch lvl-" + b.bankLevel },
        h("h3", null, "Payout " + b.id + " ", h("span", { class: "sub2", text: (b.date || "no date") + (b.utr ? " · UTR " + b.utr : "") + " · " + b.lines + " lines" })),
        grid,
        h("p", { class: "bank" }, chip(b.bankLevel, "bank"), " " + b.bankText));
      b.notes.forEach(function (n) { card.appendChild(h("p", { class: "hint", text: n })); });
      box.appendChild(card);
    });
    if (!r.bankChecked) box.appendChild(h("p", { class: "note", text: "No bank statement imported: no payout above has been checked against the bank. A payout in the report is what the gateway says it paid, not proof that it arrived." }));
    if (!r.held.length) held.appendChild(h("p", { class: "empty", text: r.warnings.some(function (w) { return w.indexOf("no held payment can be found") >= 0; }) ? "The report has no hold or status column, so held payments cannot be seen." : "No line in the report is marked on hold." }));
    r.held.forEach(function (l) {
      held.appendChild(h("p", { class: "linecard lvl-bad" }, chip("bad", "held"), " report line " + l.line + " · " + l.type + " · " + (l.orderId || l.paymentId) + " · gross " + money(l.gross) + " · net " + money(l.net)));
    });
  }

  // ───────── journal ─────────
  function renderJournal() {
    var box = clear($("journal")), d = $("journal-draft"), f = $("f2307");
    var cur = currentProfile();
    $("itc-note").textContent = cur && cur.country === "PH"
      ? "Input VAT on the gateway's fee is creditable only against the gateway's own invoice. This tool's split comes from the report's tax column. Withholding is booked as a tax credit, apart from the fees."
      : "GST on the gateway's fee is input tax credit only against the gateway's own tax invoice as it appears in your GSTR-2B. This tool's split comes from the report's tax column, and the gateway's invoice is final.";
    f.hidden = !(cur && cur.country === "PH" && result.ready);
    if (!result.ready) { d.hidden = true; return; }
    var r = result.result;
    d.hidden = !r.draft;
    d.textContent = r.draft ? "DRAFT: not for posting until these are confirmed in Gateway settings: " + r.draftReasons.join("; ") + ". Every exported row says DRAFT." : "";
    if (!r.journal.length) box.appendChild(h("p", { class: "empty", text: "No payouts to book." }));
    r.journal.forEach(function (e) {
      var tb = h("tbody");
      e.lines.forEach(function (l) {
        tb.appendChild(h("tr", null, h("td", { "data-label": "Account", text: l.account }),
          h("td", { class: "num", "data-label": "Debit", text: l.debit ? money(l.debit) : "" }),
          h("td", { class: "num", "data-label": "Credit", text: l.credit ? money(l.credit) : "" })));
      });
      tb.appendChild(h("tr", { class: "total" }, h("td", { "data-label": "Total", text: "Total" }), h("td", { class: "num", "data-label": "Debits", text: money(e.debits) }), h("td", { class: "num", "data-label": "Credits", text: money(e.credits) })));
      box.appendChild(h("div", { class: "entry" }, h("h3", null, (r.draft ? "DRAFT · " : "") + e.date + " · " + e.voucher), h("p", { class: "hint", text: e.narration }),
        h("div", { class: "tablewrap", tabindex: "0" }, h("table", { class: "breakdown stack jtable" }, h("thead", null, h("tr", null, h("th", { text: "Account" }), h("th", { class: "num", text: "Debit" }), h("th", { class: "num", text: "Credit" }))), tb))));
    });
    var out = $("f2307-out");
    $("f2307-amt").value = state.form2307 || "";
    if (r.form2307 === null || r.form2307 === undefined) out.textContent = "Withheld across these payouts: " + money(r.withheld) + ". Enter your 2307 total to compare.";
    else if (r.form2307Diff === 0) out.textContent = "Your 2307s total " + money(r.form2307) + ", the same as the " + money(r.withheld) + " withheld across these payouts.";
    else out.textContent = "Your 2307s total " + money(r.form2307) + "; " + money(r.withheld) + " was withheld across these payouts, a difference of " + money(r.form2307Diff) + ". Ask the gateway for the missing or corrected 2307.";
  }
  $("print").addEventListener("click", function () { window.print(); });
  $("f2307-save").addEventListener("click", function () {
    api("PUT", "api/form2307", { amount: $("f2307-amt").value }).then(load).catch(function (e) { flash(e.message, "bad"); });
  });

  // ───────── settings ─────────
  function renderSettings() {
    var pick = clear($("gw-pick"));
    if (!state.profiles.length) pick.appendChild(h("option", { value: "", text: "no gateway yet" }));
    state.profiles.forEach(function (p) {
      var o = h("option", { value: p.name, text: p.name + (p.name === state.current ? " (in use)" : "") });
      if (editing && editing.original === p.name) o.selected = true;
      pick.appendChild(o);
    });
    if (!editing) {
      var cur = currentProfile();
      editing = cur ? copyForm(cur) : copyForm(state.starters.IN, "");
    }
    fillForm(editing);
    var tb = clear(document.querySelector("#params tbody"));
    state.params.forEach(function (p) {
      tb.appendChild(h("tr", null, h("td", { "data-label": "Setting", text: p.label }), h("td", { "data-label": "Starting value", text: p.value }),
        h("td", { "data-label": "Basis" }, p.source + " ", h("a", { href: p.url, rel: "noreferrer", text: "source" }), " (read " + p.checked + ")"),
        h("td", { "data-label": "Status" }, chip(p.status === "your contract" ? "info" : "warn", p.status))));
    });
  }

  function copyForm(p, original) {
    var f = JSON.parse(JSON.stringify(p));
    f.original = original === undefined ? p.name : original;
    return f;
  }

  function fillForm(f) {
    $("p-name").value = f.name; $("p-country").value = f.country; $("p-cycle").value = f.cycleDays;
    $("p-biz").checked = f.businessDays; $("p-cycle-ok").checked = f.cycleConfirmed;
    $("p-tax").value = f.tax; $("p-tax-ok").checked = f.taxConfirmed; $("p-split").value = f.gstSplit || "igst";
    $("p-wht").value = f.wht; $("p-wht-ok").checked = f.whtConfirmed; $("p-wht-exempt").checked = f.whtExempt; $("p-small").checked = f.smallMerchant;
    countryView(f.country);
    var m = clear($("methods"));
    f.methods.forEach(function (x, i) { m.appendChild(methodRow(x, i)); });
    if (!f.methods.length) m.appendChild(h("p", { class: "empty", text: "No method yet. Add each one in your agreement." }));
    $("p-unconf").textContent = f.unconfirmed && f.unconfirmed.length ? "Not yet confirmed: " + f.unconfirmed.join("; ") + "." : (f.original ? "Every figure is confirmed." : "");
    $("gw-delete").hidden = !f.original;
  }

  function countryView(c) {
    document.querySelectorAll(".ph-only").forEach(function (el) { el.hidden = c !== "PH"; });
    document.querySelectorAll(".in-only").forEach(function (el) { el.hidden = c !== "IN"; });
    $("p-tax-label").textContent = c === "PH" ? "VAT on the fee, %" : "GST on the fee, %";
  }

  function methodRow(x, i) {
    var id = "m" + i + "-", box = h("input", { type: "checkbox", id: id + "c" });
    box.checked = !!x.confirmed;
    return h("div", { class: "mrow", "data-row": String(i) },
      h("div", { class: "field" }, h("label", { for: id + "n", text: "Method" }), h("input", { type: "text", id: id + "n", value: x.method, placeholder: "e.g. card", autocomplete: "off" })),
      h("div", { class: "field" }, h("label", { for: id + "p", text: "Rate %" }), h("input", { type: "text", id: id + "p", value: x.percent, inputmode: "decimal", placeholder: "e.g. 1.95", autocomplete: "off" })),
      h("div", { class: "field" }, h("label", { for: id + "f", text: "Fixed per payment" }), h("input", { type: "text", id: id + "f", value: x.fixed, inputmode: "decimal", placeholder: "0.00", autocomplete: "off" })),
      h("div", { class: "field checks" }, h("label", null, box, " confirmed")),
      h("button", { class: "btn ghost small", type: "button", "data-remove": String(i), "aria-label": "Remove method " + (x.method || (i + 1)), text: "Remove" }));
  }

  function readForm() {
    var f = { original: editing.original, name: $("p-name").value, country: $("p-country").value, cycleDays: parseInt($("p-cycle").value || "0", 10),
      businessDays: $("p-biz").checked, cycleConfirmed: $("p-cycle-ok").checked, methods: [], tax: $("p-tax").value, taxConfirmed: $("p-tax-ok").checked,
      gstSplit: $("p-country").value === "IN" ? $("p-split").value : "", wht: $("p-wht").value, whtConfirmed: $("p-wht-ok").checked,
      whtExempt: $("p-wht-exempt").checked, smallMerchant: $("p-small").checked };
    if (isNaN(f.cycleDays)) f.cycleDays = -1;
    document.querySelectorAll("#methods .mrow").forEach(function (row) {
      var i = row.dataset.row;
      f.methods.push({ method: $("m" + i + "-n").value, percent: $("m" + i + "-p").value, fixed: $("m" + i + "-f").value, confirmed: $("m" + i + "-c").checked });
    });
    return f;
  }

  $("methods").addEventListener("click", function (e) {
    var i = e.target.getAttribute && e.target.getAttribute("data-remove");
    if (i === null || i === undefined) return;
    var f = readForm(); f.methods.splice(Number(i), 1); f.unconfirmed = editing.unconfirmed;
    editing = f; fillForm(editing);
  });
  $("add-method").addEventListener("click", function () {
    var f = readForm(); f.methods.push({ method: "", percent: "", fixed: "", confirmed: false }); f.unconfirmed = editing.unconfirmed;
    editing = f; fillForm(editing);
    var last = $("m" + (f.methods.length - 1) + "-n"); if (last) last.focus();
  });
  $("p-country").addEventListener("change", function () {
    // A rate typed for one country's tax never carries over to the other's.
    var c = $("p-country").value, start = state.starters[c], f = readForm();
    f.tax = start.tax; f.taxConfirmed = false; f.wht = start.wht; f.whtConfirmed = false; f.gstSplit = start.gstSplit;
    f.methods.forEach(function (m) { m.confirmed = false; });
    f.unconfirmed = editing.unconfirmed; editing = f; fillForm(editing);
  });
  $("gw-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var f = readForm();
    api("PUT", "api/profile", f).then(function (s) {
      state = s; editing = null;
      for (var i = 0; i < s.profiles.length; i++) if (s.profiles[i].name.toLowerCase() === f.name.trim().toLowerCase()) editing = copyForm(s.profiles[i]);
      flash("Saved " + f.name.trim() + ".", "ok"); return load();
    }).catch(function (err) { flash(err.message, "bad"); });
  });
  $("gw-pick").addEventListener("change", function () {
    var name = $("gw-pick").value;
    state.profiles.forEach(function (p) { if (p.name === name) editing = copyForm(p); });
    fillForm(editing);
  });
  $("gw-new").addEventListener("click", function () {
    editing = copyForm(state.starters.IN, ""); editing.unconfirmed = []; fillForm(editing); $("p-name").focus();
  });
  $("gw-use").addEventListener("click", function () {
    api("PUT", "api/current", { name: $("gw-pick").value }).then(function () { editing = null; return load(); })
      .then(function () { flash("Now using " + state.current + ".", "ok"); }).catch(function (e) { flash(e.message, "bad"); });
  });
  $("gw-delete").addEventListener("click", function () {
    if (!editing.original || !window.confirm("Delete the gateway " + editing.original + "?")) return;
    api("DELETE", "api/profile?name=" + encodeURIComponent(editing.original)).then(function () { editing = null; return load(); })
      .then(function () { flash("Deleted.", "ok"); }).catch(function (e) { flash(e.message, "bad"); });
  });

  load();
})();
