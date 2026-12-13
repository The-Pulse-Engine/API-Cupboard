"use strict";

// Shelf data comes from shelves.json, which a user can edit by hand,
// so this file builds the page with textContent and never with innerHTML.

const api = "/_ui/api";
const $ = (id) => document.getElementById(id);
const form = $("form");
let editing = null; // the shelf in the form, or null when adding

// cupboard serve opens the page with ?token=. Keep the token in memory only and take
// it out of the address bar, so it does not stay in the history or get shared.
const token = new URLSearchParams(location.search).get("token") || "";
history.replaceState(null, "", "/");

function show(text, ok) {
  const m = $("message");
  m.textContent = text;
  m.className = ok ? "ok" : "";
  m.hidden = !text;
}

// call sends a request to the UI API and returns the response, or throws with the server's message.
async function call(method, path, body) {
  const res = await fetch(api + path, {
    method,
    headers: body === undefined ? { "X-Cupboard-Token": token } : { "X-Cupboard-Token": token, "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) throw new Error((await res.text()).trim() || res.statusText);
  return res;
}

function rule(s) {
  if (s.inject === "header") return "header " + s.header;
  if (s.inject === "query") return "query parameter " + s.query;
  return s.inject;
}

function line(text) {
  const span = document.createElement("span");
  span.textContent = text;
  return span;
}

function button(text, onClick) {
  const b = document.createElement("button");
  b.type = "button";
  b.textContent = text;
  b.addEventListener("click", onClick);
  return b;
}

async function load() {
  let shelves;
  try {
    shelves = await (await call("GET", "/shelves")).json();
  } catch (err) {
    show(err.message);
    return;
  }
  const list = $("shelves");
  list.replaceChildren();
  $("empty").hidden = shelves.length > 0;
  for (const s of shelves) {
    const li = document.createElement("li");
    const name = document.createElement("strong");
    name.textContent = s.name;
    const actions = document.createElement("div");
    actions.className = "actions";
    actions.append(
      button("Edit", () => edit(s)),
      button("Delete", () => remove(s.name)),
    );
    li.append(name, line(s.upstream), line("Key sent as: " + rule(s)));
    if (s.allow_origins && s.allow_origins.length) {
      li.append(line("Web pages allowed: " + s.allow_origins.join(", ")));
    }
    li.append(actions);
    list.append(li);
  }
}

// The log reloads every 5 seconds while the tab is visible. It stops on a failed load
// or after Quit, and restarts when the tab becomes visible again or Refresh is clicked.
const LOG_REFRESH_MS = 5000;
let logTimer = null;
let stopped = false; // set by Quit: the server is gone and the log is no longer on the page

function stopLogRefresh() {
  clearInterval(logTimer);
  logTimer = null;
}

function startLogRefresh() {
  if (logTimer !== null || document.visibilityState !== "visible") return;
  logTimer = setInterval(loadLog, LOG_REFRESH_MS);
}

async function loadLog() {
  let entries;
  try {
    entries = await (await call("GET", "/log")).json();
  } catch (err) {
    // Show the error once and stop, instead of repeating it every 5 seconds.
    stopLogRefresh();
    show(err.message);
    return;
  }
  $("log-empty").hidden = entries.length > 0;
  $("log").replaceChildren(...entries.map((e) => {
    const li = document.createElement("li");
    li.textContent = [new Date(e.time).toLocaleTimeString(), e.method, e.path, e.status, e.latency_ms + " ms"].join("  ");
    return li;
  }));
}

document.addEventListener("visibilitychange", () => {
  if (stopped) return;
  if (document.visibilityState === "visible") {
    loadLog(); // catch up on what happened while the tab was hidden
    startLogRefresh();
  } else {
    stopLogRefresh();
  }
});

function showInjectFields() {
  const inject = form.elements.inject.value;
  for (const label of form.querySelectorAll("[data-for]")) {
    label.hidden = label.dataset.for !== inject;
  }
}

function reset() {
  editing = null;
  form.reset();
  form.elements.name.readOnly = false;
  form.elements.key.placeholder = "the API key";
  $("form-title").textContent = "Add a shelf";
  $("cancel").hidden = true;
  showInjectFields();
}

function edit(s) {
  reset();
  editing = s;
  const f = form.elements;
  f.name.value = s.name;
  f.name.readOnly = true; // renaming would orphan the key in the keychain
  f.key.placeholder = "leave empty to keep the current key";
  f.upstream.value = s.upstream;
  f.inject.value = s.inject;
  f.header.value = s.header || "";
  f.query.value = s.query || "";
  f.allow_origins.value = (s.allow_origins || []).join("\n");
  $("form-title").textContent = "Edit shelf " + s.name;
  $("cancel").hidden = false;
  showInjectFields();
  f.key.focus();
}

async function remove(name) {
  if (!confirm("Delete shelf " + name + " and its key? This cannot be undone.")) return;
  try {
    await call("DELETE", "/shelves/" + encodeURIComponent(name));
    if (editing && editing.name === name) reset();
    show("Deleted shelf " + name + ".", true);
  } catch (err) {
    show(err.message);
  }
  load();
}

form.addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = form.elements;
  const inject = f.inject.value;
  const shelf = {
    name: f.name.value.trim(),
    key: f.key.value,
    upstream: f.upstream.value.trim(),
    inject,
    header: inject === "header" ? f.header.value.trim() : "",
    query: inject === "query" ? f.query.value.trim() : "",
    allow_origins: f.allow_origins.value.split("\n").map((o) => o.trim()).filter(Boolean),
  };
  if (editing && shelf.upstream !== editing.upstream) {
    // The key goes to the new URL, so ask first. The server refuses the change without this flag.
    // Ask before the try, so that Cancel keeps what the user typed.
    const sure = confirm("Send the key of shelf " + editing.name + " to a new upstream URL?\n\nOld: " +
      editing.upstream + "\nNew: " + shelf.upstream + "\n\nOnly confirm if you trust the new server.");
    if (!sure) return;
    shelf.confirm_upstream = true;
  }
  try {
    if (editing) {
      await call("PUT", "/shelves/" + encodeURIComponent(editing.name), shelf);
    } else {
      await call("POST", "/shelves", shelf);
    }
    show("Saved shelf " + shelf.name + ".", true);
    reset();
    load();
  } catch (err) {
    show(err.message);
  } finally {
    f.key.value = ""; // do not keep the key in the page longer than needed
  }
});

form.elements.inject.addEventListener("change", showInjectFields);
$("cancel").addEventListener("click", reset);
$("refresh-log").addEventListener("click", () => {
  loadLog();
  startLogRefresh(); // a click also restarts the timer after a failed load
});
$("clear-log").addEventListener("click", async () => {
  try {
    await call("POST", "/log/clear");
  } catch (err) {
    show(err.message);
    return;
  }
  loadLog();
});

$("quit").addEventListener("click", async () => {
  if (!confirm("Stop API Cupboard? Apps that use the proxy will stop working until you start it again.")) return;
  try {
    await call("POST", "/quit");
    stopped = true;
    stopLogRefresh(); // nothing left to load
    document.querySelector("main").replaceChildren(line("API Cupboard has stopped. You can close this tab."));
    $("quit").hidden = true;
  } catch (err) {
    show(err.message);
  }
});

showInjectFields();
load();
loadLog();
startLogRefresh();
