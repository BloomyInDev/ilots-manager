// The search box filters every table and a header click sorts its own; every 30 s the rows are
// swapped for fresh ones, the headers staying put so the chosen sort survives.
(function () {
	var search = document.querySelector(".tracker-search");

	function filter() {
		var q = search ? search.value.trim().toLowerCase() : "";
		document.querySelectorAll(".tracker-page tbody tr").forEach(function (tr) {
			tr.hidden = q !== "" && tr.textContent.toLowerCase().indexOf(q) < 0;
		});
	}
	if (search) search.addEventListener("input", filter);

	// numeric: true orders "9" before "10" and "9.50" before "10.00", so one comparison does it all.
	var collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });

	function key(tr, col) {
		var td = tr.cells[col];
		return td.dataset.sort || td.textContent.trim();
	}

	function sort(table) {
		var th = table.querySelector("th[aria-sort]");
		if (!th) return;
		var sign = th.getAttribute("aria-sort") === "descending" ? -1 : 1;
		var rows = Array.from(table.tBodies[0].rows);
		rows.sort(function (a, b) {
			return sign * collator.compare(key(a, th.cellIndex), key(b, th.cellIndex));
		});
		table.tBodies[0].append.apply(table.tBodies[0], rows);
	}

	document.querySelectorAll(".tracker-page table[id]").forEach(function (table) {
		table.querySelectorAll("th").forEach(function (th) {
			var button = document.createElement("button");
			button.type = "button";
			button.className = "sort";
			button.append.apply(button, th.childNodes);
			th.append(button);
			button.addEventListener("click", function () {
				var next = th.getAttribute("aria-sort") === "ascending" ? "descending" : "ascending";
				table.querySelectorAll("th[aria-sort]").forEach(function (o) { o.removeAttribute("aria-sort"); });
				th.setAttribute("aria-sort", next);
				sort(table);
			});
		});
	});

	function refresh() {
		fetch(location.href, { cache: "no-store" })
			.then(function (r) { return r.ok ? r.text() : null; })
			.then(function (html) {
				if (!html) return;
				var fresh = new DOMParser().parseFromString(html, "text/html");
				document.querySelectorAll(".tracker-page table[id]").forEach(function (table) {
					var next = fresh.getElementById(table.id);
					if (!next) return;
					table.tBodies[0].replaceWith(next.tBodies[0]);
					if (table.tFoot && next.tFoot) table.tFoot.replaceWith(next.tFoot);
					sort(table);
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
