// Links each player's row to their islet on hover.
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
})();
