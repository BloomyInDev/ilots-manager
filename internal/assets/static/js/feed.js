// Appends new events to the activity feed, and keeps it scrolled to the newest unless the reader scrolled up.
(function () {
	var list = document.querySelector(".feed");
	if (!list) return;
	var empty = document.querySelector(".feed-empty");

	function atBottom() {
		return list.scrollHeight - list.scrollTop - list.clientHeight < 24;
	}
	list.scrollTop = list.scrollHeight;

	function lastID() {
		var last = list.lastElementChild;
		return last ? last.dataset.id : "0";
	}

	function refresh() {
		fetch(list.dataset.src + "?after=" + lastID(), { cache: "no-store" })
			.then(function (r) { return r.ok ? r.text() : null; })
			.then(function (html) {
				if (!html || !html.trim()) return;
				var follow = atBottom();
				list.insertAdjacentHTML("beforeend", html);
				if (empty) empty.hidden = true;
				if (follow) list.scrollTop = list.scrollHeight;
			})
			.catch(function () {});
	}
	setInterval(refresh, 5000);
})();
