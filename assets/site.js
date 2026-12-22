(function () {
  "use strict";
  var doc = document;

  // theme
  var root = doc.documentElement;
  var tbtn = doc.querySelector(".theme");
  if (tbtn) tbtn.addEventListener("click", function () {
    var dark = root.dataset.theme ? root.dataset.theme === "dark" : matchMedia("(prefers-color-scheme: dark)").matches;
    root.dataset.theme = dark ? "light" : "dark";
    try { localStorage.setItem("theme", root.dataset.theme); } catch (e) { /* storage may be blocked */ }
  });

  // mobile menu
  var menu = doc.querySelector(".menu");
  if (menu) menu.addEventListener("click", function () {
    var open = doc.body.classList.toggle("navopen");
    menu.setAttribute("aria-expanded", open ? "true" : "false");
  });

  // copy buttons
  doc.querySelectorAll("pre.code").forEach(function (pre) {
    var b = doc.createElement("button");
    b.type = "button"; b.className = "copy"; b.textContent = "Copy";
    b.addEventListener("click", function () {
      var text = pre.querySelector("code").textContent;
      var done = function () { b.textContent = "Copied"; setTimeout(function () { b.textContent = "Copy"; }, 1400); };
      if (navigator.clipboard) navigator.clipboard.writeText(text).then(done, function () { b.textContent = "Select and copy"; });
      else b.textContent = "Select and copy";
    });
    pre.appendChild(b);
  });

  // image zoom
  doc.querySelectorAll("a.zoom").forEach(function (a) {
    a.addEventListener("click", function (e) {
      e.preventDefault();
      var box = doc.createElement("div");
      box.className = "lightbox"; box.setAttribute("role", "dialog"); box.setAttribute("aria-label", "Image");
      var img = doc.createElement("img"); img.src = a.href; img.alt = a.querySelector("img").alt;
      box.appendChild(img);
      var close = function () { box.remove(); doc.removeEventListener("keydown", onkey); a.focus(); };
      var onkey = function (ev) { if (ev.key === "Escape") close(); };
      box.addEventListener("click", close);
      doc.addEventListener("keydown", onkey);
      doc.body.appendChild(box);
    });
  });

  // table of contents highlight
  var links = [].slice.call(doc.querySelectorAll(".toc a"));
  if (links.length && "IntersectionObserver" in window) {
    var map = {};
    links.forEach(function (l) { map[l.getAttribute("href").slice(1)] = l; });
    var io = new IntersectionObserver(function (entries) {
      entries.forEach(function (en) {
        if (en.isIntersecting) { links.forEach(function (l) { l.classList.remove("on"); }); if (map[en.target.id]) map[en.target.id].classList.add("on"); }
      });
    }, { rootMargin: "-70px 0px -70% 0px" });
    doc.querySelectorAll("main h2, main h3").forEach(function (h) { io.observe(h); });
  }

  // search
  var q = doc.getElementById("q"), box = doc.getElementById("results"), data = window.SEARCH_INDEX || [];
  function esc(s) { return s.replace(/[&<>"]/g, function (c) { return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]; }); }
  function mark(text, words) {
    var out = esc(text);
    words.forEach(function (w) { out = out.replace(new RegExp("(" + w.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + ")", "ig"), "<mark>$1</mark>"); });
    return out;
  }
  function snippet(x, words) {
    var low = x.toLowerCase(), at = -1;
    for (var i = 0; i < words.length && at < 0; i++) at = low.indexOf(words[i]);
    if (at < 0) return x.slice(0, 140);
    var from = Math.max(0, at - 50);
    return (from ? "… " : "") + x.slice(from, from + 150) + " …";
  }
  function run() {
    var words = q.value.toLowerCase().split(/\s+/).filter(function (w) { return w.length > 1; });
    if (!words.length) { box.hidden = true; return; }
    var hits = [];
    data.forEach(function (p) {
      var title = p.t.toLowerCase(), body = (p.s + " " + p.x).toLowerCase(), score = 0, ok = true;
      words.forEach(function (w) {
        var inT = title.indexOf(w) >= 0, inB = body.indexOf(w) >= 0;
        if (!inT && !inB) ok = false;
        score += (inT ? 10 : 0) + (inB ? 1 : 0);
      });
      if (ok) hits.push({ p: p, score: score });
    });
    hits.sort(function (a, b) { return b.score - a.score; });
    box.innerHTML = hits.length ? hits.slice(0, 8).map(function (h) {
      return '<a href="' + h.p.u + '"><b>' + mark(h.p.t, words) + "</b><span>" + mark(snippet(h.p.x, words), words) + "</span></a>";
    }).join("") : "<p>Nothing found for “" + esc(q.value) + "”.</p>";
    box.hidden = false;
  }
  if (q) {
    q.addEventListener("input", run);
    q.addEventListener("focus", run);
    q.addEventListener("keydown", function (e) {
      if (e.key === "Escape") { box.hidden = true; q.blur(); }
      if (e.key === "ArrowDown") { var a = box.querySelector("a"); if (a) { e.preventDefault(); a.focus(); } }
      if (e.key === "Enter") { var f = box.querySelector("a"); if (f) location.href = f.getAttribute("href"); }
    });
    doc.addEventListener("click", function (e) { if (!box.contains(e.target) && e.target !== q) box.hidden = true; });
    doc.addEventListener("keydown", function (e) {
      if (e.key === "/" && !/^(INPUT|TEXTAREA|SELECT)$/.test(doc.activeElement.tagName)) { e.preventDefault(); q.focus(); }
    });
  }
})();
