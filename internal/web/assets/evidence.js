"use strict";
const notice = document.querySelector("#announcement");
const integer = new Intl.NumberFormat("en-US", { maximumFractionDigits: 0 });
const dateFormat = new Intl.DateTimeFormat(undefined, {
  year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit",
});
const icons = {
  add: "M3 8h10M8 3v10",
  import: "M8 2v8m-3-3 3 3 3-3M3 11v3h10v-3",
  play: "m5 3 7 5-7 5z",
  back: "M13 8H3m4-4L3 8l4 4",
};

function node(tag, attrs, ...children) {
  const value = document.createElement(tag);
  for (const [key, item] of Object.entries(attrs ?? {})) {
    if (item === null || item === undefined || item === false) continue;
    if (key.startsWith("on")) value.addEventListener(key.slice(2), item);
    else value.setAttribute(key, item === true ? "" : item);
  }
  const append = (item) => {
    if (Array.isArray(item)) item.forEach(append);
    else if (item instanceof Node) value.append(item);
    else if (item !== null && item !== undefined && item !== false) value.append(String(item));
  };
  children.forEach(append);
  return value;
}

function icon(name) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("class", "icon");
  svg.setAttribute("viewBox", "0 0 16 16");
  svg.setAttribute("aria-hidden", "true");
  const path = document.createElementNS(ns, "path");
  path.setAttribute("d", icons[name]);
  path.setAttribute("stroke", "currentColor");
  path.setAttribute("stroke-width", "1.45");
  path.setAttribute("stroke-linecap", "round");
  path.setAttribute("stroke-linejoin", "round");
  path.setAttribute("fill", "none");
  svg.append(path);
  return svg;
}

const text = (value, cls = "") => node("span", { class: cls }, value);
const actions = (...children) => node("div", { class: "actions" }, children);
const stack = (...children) => node("div", { class: "stack" }, children);
const code = (value) => node("code", {}, value);
const pretty = (value) => JSON.stringify(value, null, 2);
const decode = (value) => JSON.parse(value, (_key, entry, origin) => {
  // Engine payloads can contain exact integers and decimals beyond binary64.
  if (typeof entry === "number" && origin?.source && JSON.rawJSON && String(entry) !== origin.source) {
    return JSON.rawJSON(origin.source);
  }
  return entry;
});
const prettyBlock = (value) => node("pre", {}, pretty(value) ?? "—");
const date = (value) => value ? node("time", { datetime: value }, dateFormat.format(new Date(value))) : "—";
const timeMS = (value) => `${integer.format(value)} ms`;
const short = (id) => id.slice(0, 8);
const routeRun = (id) => `#runs/${id}`;
const runLink = (id, label) => node("a", { href: routeRun(id), title: id }, label ?? code(short(id)));
const button = (label, onclick, style = "", symbol = "", attrs = {}) =>
  node("button", { class: `button ${style}`, type: "button", onclick, ...attrs }, symbol && icon(symbol), label);
const linkButton = (label, href, style = "", symbol = "", attrs = {}) =>
  node("a", { class: `button ${style}`, href, ...attrs }, symbol && icon(symbol), label);
const issue = (message, success = false) => node("p", { class: `alert ${success ? "success" : "error"}`, role: success ? "status" : "alert" }, message);
const muted = (value) => node("p", { class: "muted" }, value);
const sources = { worker: "Worker event", engine: "Engine event", simulator: "Simulator observation", target: "Committed target evidence" };
const outcomes = { succeeded: "Succeeded", failed: "Failed", running: "Running", incomplete: "Incomplete" };
const verdicts = { passed: "Passed", violated: "Violated", inconclusive: "Inconclusive" };
const properties = {
  counter: "Target counter", "record-count": "Record count", "consistent-key": "Consistent operation key",
  required: "Commit required", forbidden: "Commit forbidden", "max-attempts": "Attempt limit",
  terminal: "Expected outcome", "fenced-acks": "Lease ownership",
  "at-most-one-commit": "At most one commit", "ack-has-receipt": "Acknowledgment has a receipt",
  "must-complete": "Run must complete",
};
const markers = { passed: "✓", violated: "×", inconclusive: "?", succeeded: "✓", failed: "×", running: "◷", incomplete: "!", engine: "○", simulator: "◇", target: "■" };
const badge = (kind, label = outcomes[kind] ?? sources[kind]) =>
  node("span", { class: `pill ${kind}` }, node("span", { "aria-hidden": "true" }, markers[kind]), label);
const tableCell = (value, cls = "") => node("td", { class: cls }, value);
const tableRow = (...cells) => node("tr", {}, cells);
const eventNames = {
  worker_failed: "Worker failed", operation_started: "Operation started", response_received: "Response received",
  attempt_timed_out: "Attempt timed out",
  run_started: "Run started", attempt_started: "Attempt started", retry_scheduled: "Retry scheduled",
  acknowledged: "Acknowledged", run_succeeded: "Run succeeded", run_failed: "Run failed",
  run_incomplete: "Run incomplete", retry_exhausted: "Retries exhausted", lease_timeout: "Lease expired",
  work_aborted: "Work canceled", attempt_aborted: "Attempt aborted", stale_completion: "Stale completion",
  action_returned: "Action returned", action_rejected: "Action rejected", receipt_reused: "Receipt reused",
  completion_delayed: "Completion delayed", worker_crash: "Worker crash", response_lost: "Response lost",
  duplicate_delivered: "Duplicate delivered", failure_before_action: "Failure before action",
  worker_queued: "Waiting for worker", target_commit: "Receipt committed",
};
const actionNames = { append: "Append JSON record", increment: "Increment counter", assert: "Assert target value" };
const policyNames = { "non-idempotent": "Non-idempotent", idempotent: "Idempotent" };
const faults = {
  during_attempt: ["Fail during attempt", "attempt"],
  before_action: ["Fail before action", "before_action"],
  crash_after_commit: ["Crash after target commit", "after_commit"],
  lost_response: ["Lose response after commit", "before_ack"],
  duplicate_delivery: ["Duplicate delivery", "dispatch"],
  late_completion: ["Complete after timeout", "before_action"],
};
const boundaries = {
  attempt: "During attempt",
  before_action: "Before action", after_commit: "After target commit",
  before_ack: "Before acknowledgment", dispatch: "At dispatch",
};

function pairs(values) { return Object.entries(values).map(([value, label]) => [value, label]); }

function select(value, options, onChange) {
  const el = node("select", { onchange: (e) => onChange(e.target.value) },
    options.map(([key, label]) => node("option", { value: key }, label)));
  el.value = value;
  return el;
}

function announce(message) {
  notice.textContent = message;
}

function heading(title, description, controls) {
  return node("div", { class: "page-head" },
    node("div", { class: "page-title" }, node("h1", { tabindex: "-1" }, title), description && muted(description)),
    controls);
}

function panel(title, content, aside) {
  return node("section", { class: "panel" },
    node("div", { class: "panel-title" }, node("h2", {}, title), aside),
    content);
}

function table(headers, body, cls = "", label = "") {
  return node("div", { class: `scroll-table ${cls}`, tabindex: "0", role: "region", "aria-label": label || headers.join(", ") },
    node("table", { "aria-label": label || null }, node("thead", {}, tableRow(headers.map((value) => node("th", { scope: "col" }, value)))), body));
}

function describe(rows) {
  return node("dl", { class: "data-list" }, rows.map(([label, value]) =>
    node("div", {}, node("dt", {}, label), node("dd", {}, value))));
}

function empty(title, description, controls) {
  return node("section", { class: "panel empty" }, node("div", { class: "empty-inner" },
    node("h2", {}, title), muted(description), controls));
}

function replace(container, ...children) {
  container.replaceChildren(...children.filter((child) => child != null && child !== false));
}


function keyedFilter(label, onInput, placeholder) {
  const field = node("input", { type: "search", "aria-label": label, placeholder, oninput: (e) => onInput(e.target.value) });
  return node("div", { class: "filter" }, field);
}

function timelineEntries(recording) {
  const output = [];
  const receipts = recording.receipts;
  let i = 0;
  const commit = (receipt) => output.push({
    ...receipt, source: "target", kind: "target_commit", seq: `R${receipt.seq}`, receipt: receipt.seq,
  });
  for (const event of recording.events) {
    while (i < receipts.length) {
      const receipt = receipts[i];
      if (receipt.seq !== event.receipt && receipt.timeMs >= event.timeMs && event.kind !== "run_incomplete") break;
      commit(receipts[i++]);
    }
    output.push(event);
  }
  while (i < receipts.length) commit(receipts[i++]);
  return output;
}

function receiptCard(receipt) {
  return node("article", { class: "receipt" },
    actions(node("h3", {}, `Receipt #${receipt.seq}`), badge("target", "Committed")),
    describe([
      ["Commit", code("R" + receipt.seq + " · " + timeMS(receipt.timeMs))],
      ["Lease token", code(receipt.token)], ["Operation", code(receipt.key)], ["Target", code(receipt.target)],
      ["Policy", policyNames[receipt.policy]],
    ]),
    node("div", { class: "stack tight" }, text("Payload", "label"), prettyBlock(receipt.payload),
      text("Committed result", "label"), prettyBlock(receipt.result)));
}

function invariantPanel(review, inspect) {
  const title = "Invariant checks";
  if (!review || review.error) return panel(title, muted(review?.error || "Policy evaluation unavailable."));
  const findings = review.findings;
  const firstViolation = findings.find((finding) => finding.status === "violated");

  function witnesses(label, seqs) {
    return seqs.length && node("div", { class: "witnesses" },
      text(label === "Event" ? "Events" : "Receipts", "label"),
      actions(seqs.map((seq) => button(`${label} #${seq}`, (e) => inspect(label, seq, e.currentTarget),
        "small witness", "", { "aria-controls": "event-detail" }))));
  }
  const rows = findings.map((finding) => node("details", { class: "finding", open: finding === firstViolation },
    node("summary", {},
      node("span", { class: "finding-summary" },
        node("span", {}, text(properties[finding.kind] || finding.kind, "property-name"),
          finding.key && node("code", { class: "subline" }, finding.key)),
        badge(finding.status, verdicts[finding.status]))),
    node("div", { class: "finding-evidence" },
      finding.kind === "at-most-one-commit" && node("p", {}, finding.receiptSeqs.length === 1
        ? "One commit recorded for this operation." : `${finding.receiptSeqs.length} commits recorded for this operation.`),
      finding.expected !== undefined && muted("Expected " + JSON.stringify(finding.expected) + " · Observed " + (JSON.stringify(finding.actual) ?? "unavailable")),
      node("p", { class: "muted" }, "Check ID ", code(finding.id)),
      finding.receiptSeqs.length ? witnesses("Receipt", finding.receiptSeqs) : null,
      finding.eventSeqs.length ? witnesses("Event", finding.eventSeqs) : null,
      !finding.receiptSeqs.length && !finding.eventSeqs.length && muted("This recording has no witnesses for this check."))));
  return panel(title, rows, text(`Policy v${review.policyVersion} · ${findings.length} checks`, "muted"));
}

function investigation(recorded, review) {
  const entries = timelineEntries(recorded);
  const detail = node("div", { class: "details-body", id: "event-detail" });
  const body = node("tbody", {});
  let selected = entries.find((event) => ["worker_crash", "response_lost", "stale_completion", "failure_before_action", "lease_timeout"].includes(event.kind)) ?? entries[0];
  let source = "", step = "", query = "";
  const rowButtons = new Map();
  const move = delta => {
    const visible = [...rowButtons.keys()];
    const next = visible[visible.indexOf(selected) + delta];
    if (next) pick(next);
  };
  const prev = button("Previous", () => move(-1), "small");
  const next = button("Next", () => move(1), "small");
  const count = text("", "muted");
  const jump = button("View evidence", () => detail.querySelector("h3")?.focus(), "small mobile");
  const back = button("Back to trace", () => rowButtons.get(selected)?.control.focus(), "small mobile");
  function pick(event, spoken = true, witness = null) {
    selected = event;
    const position = [...rowButtons.keys()].indexOf(event);
    prev.disabled = position <= 0;
    next.disabled = position < 0 || position >= rowButtons.size - 1;
    jump.disabled = !event;
    count.textContent = (position + 1) + " / " + rowButtons.size;
    const row = rowButtons.get(event)?.row;
    if (row && (spoken || witness)) {
      const area = row.closest(".timeline");
      const y = row.getBoundingClientRect();
      const bounds = area.getBoundingClientRect();
      if (y.top < bounds.top + 40 || y.bottom > bounds.bottom) area.scrollTop += y.top - bounds.top - bounds.height/2;
    }
    for (const [entry, { row, control }] of rowButtons) {
      row.dataset.selected = String(entry === event);
      control.setAttribute("aria-pressed", String(entry === event));
    }
    if (!event) {
      detail.replaceChildren(muted("Select an event to see its fields and any related receipt."));
      return;
    }
    const isReceipt = event.kind === "target_commit";
    const identifier = isReceipt ? `Receipt #${event.receipt}` : `Event #${event.seq}`;
    const related = recorded.receipts.filter((receipt) => receipt.seq === event.receipt || !isReceipt && event.token && receipt.token === event.token);
    const detailHeading = node("h3", { tabindex: "-1" }, `${identifier} · ${eventNames[event.kind] ?? event.kind}`);
    const start = recorded.events.find(e => e.kind === "attempt_started" && e.token === event.token);
    const policy = recorded.scenario.steps.find(s => s.id === event.step);
    const ack = event.token && recorded.events.find(e => e.kind === "acknowledged" && e.token === event.token);
    replace(detail, back,
      witness && button("Back to invariant check", () => witness.focus(), "small quiet", "back"),
      node("div", { class: "stack tight" }, badge(event.source), detailHeading),
      describe([
        ["Virtual time", code(timeMS(event.timeMs))], ["Step", code(event.step ?? "—")],
        ["Attempt", code(event.attempt ?? "—")], ["Lease token", code(event.token ?? "—")],
        ["Worker slot", code(event.worker ?? start?.worker ?? "—")],
        ...(start && policy ? [
          ["Lease window", code(start.timeMs + " – " + (start.timeMs + policy.timeoutMs) + " ms")],
          ["Acknowledgment", ack ? "Accepted · E" + ack.seq : "None recorded"],
        ] : []),
      ]),
      event.message && node("p", { class: "section-note" }, event.message),
      node("details", {},node("summary",{},"Source JSON"),prettyBlock(isReceipt ? related[0] : event)),
      !isReceipt && node("h3", {}, "Related target receipts"),
      related.length ? stack(related.map(receiptCard)) : muted("No committed receipt for this event."));
    detail.scrollTop = 0;
    if (witness) detailHeading.focus();
    else if (spoken) announce(`${identifier}. ${eventNames[event.kind] ?? event.kind}. ${related.length} related receipts.`);
  }
  function show() {
    const needle = query.trim().toLowerCase();
    const filtered = entries.filter((event) => (!source || event.source === source) && (!step || event.step === step)
      && (!needle || `${eventNames[event.kind]} ${event.step ?? ""} ${event.token ?? ""} ${event.message ?? ""}`.toLowerCase().includes(needle)));
    rowButtons.clear();
    body.replaceChildren(...filtered.map((event) => {
      const control = node("button", {
        class: "event-button", type: "button", "aria-controls": "event-detail",
        onclick: () => pick(event),
      }, eventNames[event.kind] ?? event.kind);
      const seqLabel = event.kind === "target_commit" ? `R${event.receipt}` : `E${event.seq}`;
      const lane = event.source === "engine" ? "Engine" : event.source === "target" ? "Target" : "Worker";
      const laneCells = ["Engine", "Worker", "Target"].map(label => tableCell(label === lane ?
        node("div", {class:"entry"}, text(label,"mobile"), control, code(seqLabel)) : null, label === lane ? "occupied" : "vacant"));
      const row = tableRow(tableCell(code(event.timeMs), "nowrap"), ...laneCells,
        tableCell(code(event.step ? event.step + " / " + event.attempt : "—"), "wrap"));
      rowButtons.set(event, { row, control });
      return row;
    }));
    if (!filtered.length) body.append(tableRow(node("td", { colspan: "5", class: "section-note" }, "No matching events.")));
    pick(filtered.includes(selected) ? selected : filtered[0], false);
  }
  const search = keyedFilter("Search timeline", (value) => { query = value; show(); }, "Filter events or lease token");
  const sourceSelect = select("", [["", "All sources"], ...pairs(sources)], (value) => { source = value; show(); });
  const stepSelect = select("", [["", "All steps"], ...recorded.scenario.steps.map(({ id }) => [id, id])], (value) => { step = value; show(); });
  sourceSelect.setAttribute("aria-label", "Filter by source");
  stepSelect.setAttribute("aria-label", "Filter by step");
  function inspect(label, seq, witness) {
    const entry = label === "Receipt"
      ? entries.find((e) => e.kind === "target_commit" && e.receipt === seq)
      : entries.find((e) => e.seq === seq);
    if (!entry) {
      announce(`${label} #${seq} is unavailable in this recording.`);
      return;
    }
    if (!rowButtons.has(entry)) {
      query = source = step = "";
      search.querySelector("input").value = sourceSelect.value = stepSelect.value = "";
      show();
    }
    pick(entry, false, witness);
  }
  show();
  return stack(node("div", { class: "detail-grid" },
    panel("Execution timeline", node("div", {}, node("div", { class: "timeline-controls" },
      search, node("div", { class: "field" }, sourceSelect), node("div", { class: "field" }, stepSelect), jump),
      table(["Virtual ms", "Engine", "Worker", "Target", "Step / try"], body, "timeline", "Run timeline")),
      actions(count, prev, next)),
    panel("Event details", detail)),
    invariantPanel(review, inspect));
}

