// Follows the room's stream: appends new activity lines, keeps each player's status fresh and tells
// panels.js which module boxes changed.
(function () {
	var list = document.querySelector(".feed");
	var root = document.querySelector(".room-layout");
	if (!root || !window.EventSource) return;
	var empty = document.querySelector(".feed-empty");

	function atBottom() {
		return list.scrollHeight - list.scrollTop - list.clientHeight < 24;
	}
	if (list) list.scrollTop = list.scrollHeight;

	var last; // the newest activity line's id

	function open() {
		var url = new URL(root.dataset.live, location.href);
		if (last) url.searchParams.set("after", last);
		var source = new EventSource(url);
		source.addEventListener("feed", onFeed);
		source.addEventListener("status", onStatus);
		source.addEventListener("open", function () { tiles(null); });
		source.addEventListener("tiles", function (e) { tiles(JSON.parse(e.data)); });
		source.addEventListener("module", function (e) {
			var msg = JSON.parse(e.data);
			var box = root.querySelector('[data-module="' + msg.module + '"]');
			if (box) box.dispatchEvent(new CustomEvent("module:message", { detail: msg.data }));
		});
		// A dropped stream reopens by itself, but not one answered with an error, such as a proxy's
		// 502 during a restart.
		source.addEventListener("error", function () {
			if (source.readyState === EventSource.CLOSED) setTimeout(open, 10000);
		});
	}

	function tiles(changed) {
		document.dispatchEvent(new CustomEvent("live:tiles", { detail: changed }));
	}

	function onFeed(e) {
		last = e.lastEventId;
		if (!list) return; // a manager hid the activity card
		var follow = atBottom();
		list.insertAdjacentHTML("beforeend", JSON.parse(e.data).html);
		if (empty) empty.hidden = true;
		if (follow) list.scrollTop = list.scrollHeight;
	}

	function label(s) {
		if (s.goal && s.online) return "Goal, online";
		if (s.goal) return "Goal";
		if (s.released) return s.online ? "Released, online" : "Released";
		return s.online ? "Online" : "Offline";
	}

	function onStatus(e) {
		var data = JSON.parse(e.data);
		var players = data.players || {};
		root.querySelectorAll("[data-slot]").forEach(function (el) {
			var s = players[el.dataset.slot] || {};
			el.dataset.state = s.goal ? "goal" : s.released ? "released" : s.online ? "online" : "offline";
			el.dataset.online = String(!!s.online);
			var text = el.querySelector(".pstatus");
			if (text) text.textContent = label(s);
		});
		var tag = document.querySelector(".room-head .status");
		if (tag) {
			tag.classList.toggle("running", data.state === "running");
			tag.textContent = data.state;
		}
		var ended = document.querySelector(".room-head .ended");
		if (ended) ended.hidden = !data.ended;
		var connect = document.querySelector(".connect");
		if (connect) connect.innerHTML = data.connect;
	}

	open();

	// The stream shows the start's progress, so the form needs no page load.
	document.addEventListener("submit", function (e) {
		var form = e.target.closest("form.wake");
		if (!form) return;
		e.preventDefault();
		form.querySelector("button").disabled = true;
		fetch(form.action, { method: "POST", headers: { Accept: "text/plain" } }).then(function (res) {
			if (!res.ok) form.submit();
		}, function () {
			form.submit();
		});
	});
})();
