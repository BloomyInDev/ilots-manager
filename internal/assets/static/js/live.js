// Follows the room's stream: appends new activity lines and keeps each player's status fresh.
(function () {
	var list = document.querySelector(".feed");
	if (!list || !window.EventSource) return;
	var root = document.querySelector(".room-layout");
	var empty = document.querySelector(".feed-empty");

	function atBottom() {
		return list.scrollHeight - list.scrollTop - list.clientHeight < 24;
	}
	list.scrollTop = list.scrollHeight;

	var last = list.lastElementChild;
	var source = new EventSource(list.dataset.live + "?after=" + (last ? last.dataset.id : "0"));

	source.addEventListener("feed", function (e) {
		var follow = atBottom();
		list.insertAdjacentHTML("beforeend", JSON.parse(e.data).html);
		if (empty) empty.hidden = true;
		if (follow) list.scrollTop = list.scrollHeight;
	});

	function label(s) {
		if (s.goal && s.online) return "Goal, online";
		if (s.goal) return "Goal";
		return s.online ? "Online" : "Offline";
	}

	source.addEventListener("status", function (e) {
		var data = JSON.parse(e.data);
		var players = data.players || {};
		root.querySelectorAll("[data-slot]").forEach(function (el) {
			var s = players[el.dataset.slot] || {};
			el.dataset.state = s.goal ? "goal" : s.online ? "online" : "offline";
			el.dataset.online = String(!!s.online);
			var text = el.querySelector(".pstatus");
			if (text) text.textContent = label(s);
		});
		var tag = document.querySelector(".room-head .status");
		if (tag) {
			tag.classList.toggle("running", data.state === "running");
			tag.textContent = data.state;
		}
		var connect = document.querySelector(".connect");
		if (connect) connect.innerHTML = data.connect;
	});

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
