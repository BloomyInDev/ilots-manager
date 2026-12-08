// Sends console commands without leaving the page and keeps the server output fresh.
(function () {
	var log = document.querySelector(".console-log");
	var form = document.querySelector(".console-form");
	if (!log || !form) return;
	var input = form.querySelector("input");

	function atBottom() {
		return log.scrollHeight - log.scrollTop - log.clientHeight < 24;
	}
	log.scrollTop = log.scrollHeight;

	function refresh() {
		fetch(log.dataset.src, { cache: "no-store" })
			.then(function (r) { return r.ok ? r.text() : null; })
			.then(function (text) {
				if (text === null || text === log.textContent) return;
				var follow = atBottom();
				log.textContent = text;
				if (follow) log.scrollTop = log.scrollHeight;
			})
			.catch(function () {});
	}
	setInterval(refresh, 2000);

	form.addEventListener("submit", function (e) {
		e.preventDefault();
		var body = new URLSearchParams(new FormData(form));
		fetch(form.action, { method: "POST", body: body, headers: { Accept: "text/plain" } })
			.then(function (r) {
				if (r.ok) {
					input.value = "";
					setTimeout(refresh, 300);
				} else {
					input.setCustomValidity("The room is asleep: open its page to wake it.");
					input.reportValidity();
				}
			})
			.catch(function () {});
	});
	input.addEventListener("input", function () { input.setCustomValidity(""); });
})();
