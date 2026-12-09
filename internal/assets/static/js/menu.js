// Closes the user menu on a click outside it or on Escape.
document.addEventListener("click", (e) => {
	for (const menu of document.querySelectorAll("details.user-menu[open]")) {
		if (!menu.contains(e.target)) menu.open = false;
	}
});
document.addEventListener("keydown", (e) => {
	if (e.key !== "Escape") return;
	for (const menu of document.querySelectorAll("details.user-menu[open]")) {
		menu.open = false;
		menu.querySelector("summary").focus();
	}
});
