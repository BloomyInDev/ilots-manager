// The text client: follows its stream, sends what is typed, and fills the box from the hint picker.
(function () {
	var root = document.querySelector(".client-layout");
	if (!root || !window.EventSource) return;
	var log = root.querySelector(".client-log");
	var status = root.querySelector(".client-status");
	var form = root.querySelector(".client-form");
	var input = form.querySelector("input[name=text]");
	var session = form.querySelector("input[name=session]");
	var button = form.querySelector("button");
	var search = root.querySelector(".pick-search");
	var maxLines = 1000;

	function atBottom() {
		return log.scrollHeight - log.scrollTop - log.clientHeight < 24;
	}

	function setSession(id) {
		session.value = id;
		input.disabled = button.disabled = !id;
	}

	function filter() {
		var q = search.value.trim().toLowerCase();
		root.querySelectorAll(".pick-list li").forEach(function (li) {
			li.hidden = q !== "" && li.textContent.toLowerCase().indexOf(q) < 0;
		});
	}
	search.addEventListener("input", filter);

	var source = new EventSource(root.dataset.stream);
	source.addEventListener("status", function (e) {
		var data = JSON.parse(e.data);
		status.innerHTML = data.html;
		setSession(data.session || "");
	});
	source.addEventListener("lines", function (e) {
		var follow = atBottom();
		log.insertAdjacentHTML("beforeend", JSON.parse(e.data).html);
		while (log.children.length > maxLines) log.firstElementChild.remove();
		if (follow) log.scrollTop = log.scrollHeight;
	});
	source.addEventListener("hints", function (e) {
		var fresh = document.createElement("template");
		fresh.innerHTML = JSON.parse(e.data).html;
		[".client-hints-body", ".client-picks"].forEach(function (sel) {
			var next = fresh.content.querySelector(sel);
			if (next) root.querySelector(sel).replaceWith(next);
		});
		filter();
	});
	// EventSource joins again by itself, with a new session, unless the room refuses this browser.
	source.addEventListener("error", function () {
		setSession("");
		if (source.readyState !== EventSource.CLOSED) return;
		status.innerHTML = '<p class="hint">This page lost its access to the room, maybe because the password changed: <a href="">reload it</a>.</p>';
	});

	root.addEventListener("click", function (e) {
		var pick = e.target.closest(".pick");
		if (!pick || input.disabled) return;
		input.value = pick.closest(".pick-list").dataset.command + " " + pick.dataset.name;
		input.focus();
	});

	form.addEventListener("submit", function (e) {
		e.preventDefault();
		var body = new URLSearchParams(new FormData(form));
		fetch(form.action, { method: "POST", body: body }).then(function (r) {
			if (r.ok) {
				input.value = "";
				return;
			}
			input.setCustomValidity(r.status === 400 ? "Send one line of text." : "Not in the room right now.");
			input.reportValidity();
		}, function () {});
	});
	input.addEventListener("input", function () { input.setCustomValidity(""); });

	root.addEventListener("submit", function (e) {
		var wake = e.target.closest("form.wake");
		if (!wake) return;
		e.preventDefault();
		wake.querySelector("button").disabled = true;
		fetch(wake.action, { method: "POST", headers: { Accept: "text/plain" } });
	});
})();
