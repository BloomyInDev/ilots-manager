// One tooltip for every [data-tip], fixed so the scrolling feed and tables don't clip it.
// Mice show it on hover; touch shows it on tap.
(function () {
	const tip = document.createElement("div");
	tip.className = "tip";
	tip.setAttribute("role", "tooltip");
	tip.hidden = true;
	let current = null;

	// A <time> with an empty data-tip shows its date in the reader's own timezone.
	function text(el) {
		if (el.dataset.tip || !el.dateTime) return el.dataset.tip;
		return new Date(el.dateTime).toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
	}

	function show(el) {
		current = el;
		tip.textContent = text(el);
		tip.hidden = false;
		if (!tip.isConnected) document.body.append(tip);
		const r = el.getBoundingClientRect();
		const t = tip.getBoundingClientRect();
		const left = Math.min(Math.max(4, r.left + r.width / 2 - t.width / 2), innerWidth - t.width - 4);
		const above = r.top - t.height - 6;
		tip.style.left = left + "px";
		tip.style.top = (above < 4 ? r.bottom + 6 : above) + "px";
	}

	function hide() {
		current = null;
		tip.hidden = true;
	}

	document.addEventListener("pointerover", (e) => {
		const el = e.pointerType === "mouse" && e.target.closest("[data-tip]");
		if (el) show(el);
	});
	document.addEventListener("pointerout", (e) => {
		if (e.pointerType === "mouse" && current && !current.contains(e.relatedTarget)) hide();
	});
	document.addEventListener("click", (e) => {
		if (e.pointerType === "mouse") return;
		const el = e.target.closest("[data-tip]");
		if (el && el !== current) show(el);
		else hide();
	});
	addEventListener("scroll", hide, true);
})();
