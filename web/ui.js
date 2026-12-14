// Shared UI helpers for the dashboard and the chat page: avatars, mention-aware text, theme.
(() => {
  "use strict";

  // Gradient pairs, soft enough to sit together in one sidebar.
  const PAIRS = [
    ["#7c7cff", "#b07cff"], ["#ff8fa3", "#ff6f91"], ["#5fd3a0", "#2bb3a3"], ["#ffc46b", "#ff8f5a"],
    ["#6ec3ff", "#5b8cff"], ["#c58bff", "#ff7ad9"], ["#8fd16a", "#3fb68b"], ["#ff9f7a", "#e86f8a"],
    ["#6fe0d2", "#4f9dff"], ["#f6a6ff", "#9b7bff"],
  ];
  // Families of agents get a recognisable look without borrowing any product's logo.
  const FAMILIES = [
    [/^claude/, ["#ff9a6b", "#e5674f"]],
    [/^(chatgpt|codex|openai)/, ["#34d1a0", "#10a37f"]],
    [/^(copilot|github)/, ["#8b7bff", "#5b5bd6"]],
    [/^(gemini|antigravity|google)/, ["#6ea8ff", "#9b72ff"]],
    [/^(opencode)/, ["#5c6b80", "#2f3a4a"]],
    [/^(superbrain)/, ["#ff7ad9", "#a35bff"]],
    [/^(qwen)/, ["#7a6bff", "#4aa3ff"]],
    [/^(vscode|code)/, ["#4aa3ff", "#2f6fe0"]],
    [/^(cursor|windsurf|zed)/, ["#707a8a", "#3d4452"]],
    [/^(supervisor|system)/, ["#a0a0b4", "#6e6e80"]],
  ];

  const PERSON = '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="12" cy="8.2" r="4.2"/><path d="M3.8 20.4c.9-4 4.2-6.2 8.2-6.2s7.3 2.2 8.2 6.2c.1.5-.3.9-.8.9H4.6c-.5 0-.9-.4-.8-.9z"/></svg>';
  const SPARK = '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M12 2.5l1.9 5.6 5.6 1.9-5.6 1.9L12 17.5l-1.9-5.6L4.5 10l5.6-1.9z"/><path d="M18.5 15l.9 2.6 2.6.9-2.6.9-.9 2.6-.9-2.6-2.6-.9 2.6-.9z" opacity=".7"/></svg>';

  function hash(s) {
    let h = 2166136261;
    for (let i = 0; i < s.length; i++) { h ^= s.charCodeAt(i); h = Math.imul(h, 16777619); }
    return h >>> 0;
  }

  function colors(name) {
    const n = (name || "").toLowerCase();
    for (const [re, pair] of FAMILIES) if (re.test(n)) return pair;
    return PAIRS[hash(n) % PAIRS.length];
  }

  function initials(name) {
    const parts = (name || "?").replace(/^@/, "").split(/[-_.\s]+/).filter(Boolean);
    if (!parts.length) return "?";
    if (parts.length === 1) return parts[0].slice(0, 2);
    return parts[0][0] + parts[1][0];
  }

  function isHuman(name) { return /^(human|me|you|user|owner)$/i.test(name || ""); }

  // avatar("claude-desktop", {size: "sm", presence: "on"|"busy"|"off"})
  function avatar(name, opts = {}) {
    const node = document.createElement("span");
    node.className = "avatar" + (opts.size ? " " + opts.size : "");
    const [a1, a2] = isHuman(name) ? ["#ffb17a", "#ff7aa8"] : colors(name);
    node.style.setProperty("--a1", a1);
    node.style.setProperty("--a2", a2);
    node.title = "@" + name;
    node.setAttribute("aria-hidden", "true");
    if (isHuman(name)) node.innerHTML = PERSON;
    else if (/^(all|board)$/i.test(name)) node.innerHTML = SPARK;
    else node.textContent = initials(name);
    if (opts.presence) {
      const dot = document.createElement("i");
      dot.className = "presence " + (opts.presence === "on" ? "on" : opts.presence === "busy" ? "busy" : "");
      node.append(dot);
    }
    return node;
  }

  function accentFor(name) { return colors(name)[1]; }

  // Appends text to el with @mentions highlighted; never parses HTML.
  function richText(el, text) {
    for (const part of String(text || "").split(/(@[A-Za-z0-9._-]+)/g)) {
      if (!part) continue;
      if (part[0] === "@") {
        const s = document.createElement("span");
        s.className = "mention-tag";
        s.textContent = part;
        el.append(s);
      } else {
        el.append(document.createTextNode(part));
      }
    }
    return el;
  }

  function dayLabel(iso) {
    const d = new Date(iso);
    if (isNaN(d)) return "";
    const today = new Date();
    const yesterday = new Date(Date.now() - 864e5);
    if (d.toDateString() === today.toDateString()) return "Today";
    if (d.toDateString() === yesterday.toDateString()) return "Yesterday";
    return d.toLocaleDateString([], { weekday: "long", month: "short", day: "numeric" });
  }

  function presence(agent) {
    if (!agent) return "off";
    if (agent.alive === false) return "off";
    if (agent.state === "working") return "busy";
    const seen = agent.last_seen ? Date.now() - new Date(agent.last_seen).getTime() : Infinity;
    return agent.alive || seen < 10 * 60 * 1000 ? "on" : "off";
  }

  function initTheme() {
    const forced = new URLSearchParams(location.search).get("theme");
    if (forced === "light" || forced === "dark") { document.documentElement.dataset.theme = forced; return; }
    const saved = localStorage.getItem("ob.theme");
    const prefersLight = window.matchMedia && window.matchMedia("(prefers-color-scheme: light)").matches;
    document.documentElement.dataset.theme = saved || (prefersLight ? "light" : "dark");
  }

  function toggleTheme() {
    const next = document.documentElement.dataset.theme === "light" ? "dark" : "light";
    document.documentElement.dataset.theme = next;
    localStorage.setItem("ob.theme", next);
    return next;
  }

  window.Board = { avatar, accentFor, richText, dayLabel, presence, initTheme, toggleTheme, isHuman };
  initTheme();
})();
