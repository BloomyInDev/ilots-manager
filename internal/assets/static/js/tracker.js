// The search box filters every table; every 30 s the tables are swapped for fresh ones.
(function () {
	var search = document.querySelector(".tracker-search");

	function filter() {
		var q = search ? search.value.trim().toLowerCase() : "";
		document.querySelectorAll(".tracker-page tbody tr").forEach(function (tr) {
			tr.hidden = q !== "" && tr.textContent.toLowerCase().indexOf(q) < 0;
		});
	}
	if (search) search.addEventListener("input", filter);

	function refresh() {
		fetch(location.href, { cache: "no-store" })
			.then(function (r) { return r.ok ? r.text() : null; })
			.then(function (html) {
				if (!html) return;
				var fresh = new DOMParser().parseFromString(html, "text/html");
				document.querySelectorAll(".tracker-page table[id]").forEach(function (table) {
					var next = fresh.getElementById(table.id);
					if (next) table.replaceWith(next);
				});
				var summary = document.querySelector(".tracker-summary");
				var nextSummary = fresh.querySelector(".tracker-summary");
				if (summary && nextSummary) summary.replaceWith(nextSummary);
				filter();
			})
			.catch(function () {});
	}
	setInterval(refresh, 30000);
})();
