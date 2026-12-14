// Renders a module's box again when the room's stream says it changed.
(function () {
	var EVERY = 3000; // a release changes a box hundreds of times at once
	var panels = document.querySelectorAll(".module-panel[data-src]");

	function refresh(panel) {
		var body = panel.querySelector(".module-body");
		panel.stale = true;
		// Leave a box alone while the reader types in it.
		if (panel.busy || document.hidden || body.contains(document.activeElement)) return;
		panel.stale = false;
		panel.busy = true;
		fetch(panel.dataset.src, { cache: "no-store" })
			.then(function (r) { return r.ok ? r.text() : null; })
			.then(function (html) {
				if (html === null || html === panel.lastHTML) return;
				if (body.contains(document.activeElement)) {
					panel.stale = true;
					return;
				}
				panel.lastHTML = html;
				body.innerHTML = html;
			})
			.catch(function () {})
			.then(function () {
				setTimeout(function () {
					panel.busy = false;
					if (panel.stale) refresh(panel);
				}, EVERY);
			});
	}

	function retry() {
		panels.forEach(function (panel) {
			if (panel.stale) refresh(panel);
		});
	}
	document.addEventListener("visibilitychange", retry);
	document.addEventListener("focusout", function () { setTimeout(retry); });

	// live.js sends the changed modules, or null when the stream opens: anything may have been missed.
	document.addEventListener("live:tiles", function (e) {
		panels.forEach(function (panel) {
			if (e.detail && !e.detail.includes(panel.dataset.module)) return;
			// A module with a script keeps its own box fresh.
			if ("scripted" in panel.dataset) panel.dispatchEvent(new CustomEvent("module:stale"));
			else refresh(panel);
		});
	});
})();
