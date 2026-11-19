// Links each player's row to their islet on hover, and keeps everyone's status fresh.
(function () {
	var root = document.querySelector(".room-layout");
	if (!root) return;

	function mark(e, on) {
		var el = e.target.closest("[data-slot]");
		if (!el) return;
		root.querySelectorAll('[data-slot="' + el.dataset.slot + '"]').forEach(function (m) {
			m.classList.toggle("hl", on);
		});
	}
	root.addEventListener("mouseover", function (e) { mark(e, true); });
	root.addEventListener("mouseout", function (e) { mark(e, false); });

	function label(s) {
		if (s.goal && s.online) return "Goal, online";
		if (s.goal) return "Goal";
		return s.online ? "Online" : "Offline";
	}

	function refresh() {
		fetch(location.pathname.replace(/\/$/, "") + "/status.json", { cache: "no-store" })
			.then(function (r) { return r.ok ? r.json() : null; })
			.then(function (data) {
				if (!data) return;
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
					tag.classList.toggle("running", data.running);
					tag.textContent = data.running ? "running" : "asleep";
				}
			})
			.catch(function () {});
	}
	setInterval(refresh, 15000);
})();
