// Renders the module boxes again every so often, while the page is in view.
(function () {
	var panels = document.querySelectorAll(".module-panel[data-src]");
	if (!panels.length) return;

	function refresh() {
		if (document.hidden) return;
		panels.forEach(function (panel) {
			fetch(panel.dataset.src, { cache: "no-store" })
				.then(function (r) { return r.ok ? r.text() : null; })
				.then(function (html) {
					var body = panel.querySelector(".module-body");
					// Leave a box alone while the reader types in it.
					if (html === null || !body || html === panel.lastHTML || body.contains(document.activeElement)) return;
					panel.lastHTML = html;
					body.innerHTML = html;
				})
				.catch(function () {});
		});
	}
	setInterval(refresh, 15000);
})();
