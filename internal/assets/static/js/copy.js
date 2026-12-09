// Copy buttons: put the address on the clipboard and say so for a moment.
(function () {
	document.addEventListener("click", function (e) {
		var btn = e.target.closest("button.copy");
		if (!btn || !navigator.clipboard) return;
		navigator.clipboard.writeText(btn.dataset.copy).then(function () {
			btn.textContent = "Copied";
			setTimeout(function () { btn.textContent = "Copy"; }, 1500);
		});
	});
})();
