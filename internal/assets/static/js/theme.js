// Loaded in <head> without defer so a saved theme applies before the first paint.
(function () {
	var root = document.documentElement;
	try {
		var saved = localStorage.getItem("theme");
		if (saved === "light" || saved === "dark") root.dataset.theme = saved;
	} catch (e) {}

	function current() {
		if (root.dataset.theme) return root.dataset.theme;
		return matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
	}

	function label(button) {
		button.setAttribute("aria-label", current() === "dark" ? "Switch to light theme" : "Switch to dark theme");
	}

	document.addEventListener("DOMContentLoaded", function () {
		var button = document.getElementById("theme-toggle");
		if (!button) return;
		label(button);
		button.addEventListener("click", function () {
			root.dataset.theme = current() === "dark" ? "light" : "dark";
			try {
				localStorage.setItem("theme", root.dataset.theme);
			} catch (e) {}
			label(button);
		});
	});
})();
