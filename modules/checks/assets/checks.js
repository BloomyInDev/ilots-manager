// <checks-chart src="…/data">: loads the whole chart once, then adds each check the module sends.
(function () {
	var HOUR = 3600e3;
	var WIDTH = 1000; // the x axis' own unit: sessions laid end to end, see layout()
	var DASHES = [[], [7, 4], [2, 3]]; // tells apart players sharing a color
	var STEPS = [0.25, 0.5, 1, 2, 3, 6, 12, 24, 48, 168].map(function (h) { return h * HOUR; });

	function recall(key) {
		try { return JSON.parse(localStorage.getItem(key)); } catch (e) { return null; }
	}
	function remember(key, value) {
		try { localStorage.setItem(key, JSON.stringify(value)); } catch (e) {}
	}

	// How many of the sorted times are at or before t.
	function countAt(times, t) {
		var lo = 0, hi = times.length;
		while (lo < hi) {
			var mid = (lo + hi) >> 1;
			if (times[mid] <= t) lo = mid + 1;
			else hi = mid;
		}
		return lo;
	}

	// Places the sessions worth drawing, those with a check and the open one, end to end: each is as
	// wide as it lasted, above a minimum that keeps a short one visible.
	function layout(data) {
		var shown = data.sessions.filter(function (s) {
			return s.o || data.players.some(function (p) { return countAt(p.checks, s.e) > countAt(p.checks, s.s - 1); });
		});
		var n = shown.length;
		var gap = n > 1 ? Math.min(25, WIDTH / (4 * n)) : 0;
		var room = WIDTH - gap * (n - 1);
		var least = Math.min(40, room / (2 * n));
		var span = shown.reduce(function (sum, s) { return sum + s.e - s.s; }, 0);
		var x = 0;
		return shown.map(function (s) {
			var w = span ? least + (room - least * n) * (s.e - s.s) / span : room / n;
			var seg = { s: s.s, e: s.e, x: x, w: w };
			x += w + gap;
			return seg;
		});
	}

	function xOf(seg, t) {
		return seg.e === seg.s ? seg.x : seg.x + seg.w * (t - seg.s) / (seg.e - seg.s);
	}

	// The time at x, or null between two sessions.
	function timeAt(segs, x) {
		var seg = segs.find(function (g) { return x >= g.x && x <= g.x + g.w; });
		return seg ? seg.s + (seg.e - seg.s) * (x - seg.x) / seg.w : null;
	}

	// The hour with the most checks, the earliest on a tie.
	function busiestHour(players) {
		var all = players.flatMap(function (p) { return p.checks; }).sort(function (a, b) { return a - b; });
		var best = { n: 0, from: 0 };
		for (var i = 0, j = 0; i < all.length; i++) {
			while (all[j] <= all[i] - HOUR) j++;
			if (i - j + 1 > best.n) best = { n: i - j + 1, from: all[j] };
		}
		return best;
	}

	function clock(t) {
		return new Date(t).toLocaleTimeString("en", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
	}
	function day(t) {
		return new Date(t).toLocaleDateString("en", { month: "short", day: "numeric" });
	}

	// Each session's start, then round times inside it, where their text fits.
	function ticks(segs, pixels) {
		var out = [], right = -Infinity, lastDay = "";
		function put(x, t) {
			var text = day(t) === lastDay ? clock(t) : day(t) + " " + clock(t);
			var half = text.length * 3.3 * WIDTH / pixels;
			if (x - half < right) return;
			out.push({ value: x, label: text });
			right = x + half + 10 * WIDTH / pixels;
			lastDay = day(t);
		}
		segs.forEach(function (g) {
			put(g.x, g.s);
			if (g.e === g.s) return;
			var step = STEPS.find(function (ms) { return xOf(g, g.s + ms) - g.x >= 70 * WIDTH / pixels; });
			if (!step) return;
			var offset = new Date(g.s).getTimezoneOffset() * 60e3;
			for (var t = (Math.floor((g.s - offset) / step) + 1) * step + offset; t < g.e; t += step) put(xOf(g, t), t);
		});
		return out;
	}

	// Every player's count at the cursor's time, wherever their last check is.
	Chart.Interaction.modes.atTime = function (chart, e) {
		var x = chart.scales.x.getValueForPixel(e.x);
		if (timeAt(chart.segs, x) === null) return [];
		chart.cursor = x;
		return chart.getSortedVisibleDatasetMetas().map(function (meta) {
			var points = chart.data.datasets[meta.index].data;
			var i = points.length - 1;
			while (i > 0 && points[i].x > x) i--;
			return { element: meta.data[i], datasetIndex: meta.index, index: i };
		});
	};
	Chart.Tooltip.positioners.cursor = function (items, at) { return items.length ? { x: at.x, y: at.y } : false; };

	// Behind the lines: the busiest hour, the breaks between sessions and the cursor.
	var backdrop = {
		id: "backdrop",
		// The constructor already draws once, before render() sets these.
		beforeInit: function (chart) {
			chart.segs = [];
			chart.busiest = { n: 0, from: 0 };
			chart.colors = {};
		},
		beforeDatasetsDraw: function (chart) {
			var ctx = chart.ctx, area = chart.chartArea, x = chart.scales.x, colors = chart.colors;
			function band(from, to) {
				ctx.rect(x.getPixelForValue(from), area.top, x.getPixelForValue(to) - x.getPixelForValue(from), area.height);
			}
			ctx.save();
			ctx.fillStyle = colors.accent;
			ctx.globalAlpha = 0.1;
			chart.segs.forEach(function (g) {
				var from = Math.max(chart.busiest.from, g.s), to = Math.min(chart.busiest.from + HOUR, g.e);
				if (from >= to) return;
				ctx.beginPath();
				band(xOf(g, from), xOf(g, to));
				ctx.fill();
			});
			ctx.globalAlpha = 1;
			ctx.strokeStyle = colors.line;
			ctx.fillStyle = colors.bg;
			ctx.setLineDash([3, 3]);
			chart.segs.slice(1).forEach(function (g, i) {
				var before = chart.segs[i].x + chart.segs[i].w, pad = (g.x - before) / 4;
				ctx.beginPath();
				band(before + pad, g.x - pad);
				ctx.fill();
				ctx.stroke();
			});
			if (chart.tooltip && chart.tooltip.getActiveElements().length) {
				var at = x.getPixelForValue(chart.cursor);
				ctx.setLineDash([]);
				ctx.strokeStyle = colors.muted;
				ctx.beginPath();
				ctx.moveTo(at, area.top);
				ctx.lineTo(at, area.bottom);
				ctx.stroke();
			}
			ctx.restore();
		},
	};

	class ChecksChart extends HTMLElement {
		connectedCallback() {
			var self = this;
			this.src = this.getAttribute("src");
			this.off = new Set(recall("checks:hidden:" + this.src) || []);
			this.abort = new AbortController();
			var listen = { signal: this.abort.signal };
			var box = this.closest(".module-panel") || this;
			box.addEventListener("module:message", function (e) { self.receive(e.detail); }, listen);
			box.addEventListener("module:stale", function () { self.load(); }, listen);

			this.views = Array.from(this.querySelectorAll("input"));
			var saved = recall("checks:view");
			this.views.forEach(function (input) {
				if (saved) input.checked = input.value === saved;
				input.addEventListener("change", function () {
					remember("checks:view", input.value);
					self.draw();
				});
			});

			// The canvas can't follow CSS variables.
			this.theme = new MutationObserver(function () { self.draw(); });
			this.theme.observe(document.documentElement, { attributeFilter: ["data-theme"] });
			matchMedia("(prefers-color-scheme: dark)").addEventListener("change", function () { self.draw(); }, listen);
			this.load();
		}

		disconnectedCallback() {
			this.abort.abort();
			this.theme.disconnect();
			if (this.chart) this.chart.destroy();
			this.chart = null;
		}

		// Messages that come meanwhile wait, since the answer may or may not include them.
		load() {
			var self = this;
			if (this.waiting) {
				this.again = true;
				return;
			}
			this.waiting = [];
			fetch(this.src, { cache: "no-store" })
				.then(function (r) {
					if (!r.ok) throw new Error(r.status);
					return r.json();
				})
				.then(function (data) {
					self.data = data;
					self.draw();
				})
				.catch(function () {
					if (!self.data) self.querySelector("[data-note]").textContent = "The chart could not be loaded.";
				})
				.then(function () {
					var waiting = self.waiting, again = self.again;
					self.waiting = null;
					self.again = false;
					if (again) self.load();
					else if (self.data) waiting.forEach(self.receive, self);
				});
		}

		receive(msg) {
			if (this.waiting) {
				this.waiting.push(msg);
				return;
			}
			var data = this.data;
			var open = data && data.sessions.find(function (s) { return s.o; });
			if (msg.n && data && msg.n <= data.n) return;
			if (!open || msg.reload || (msg.n && msg.n !== data.n + 1)) {
				this.load();
				return;
			}
			open.e = Math.max(open.e, msg.t || msg.now);
			if (msg.n) {
				data.n = msg.n;
				var player = data.players.find(function (p) { return p.slot === msg.slot; });
				if (player) player.checks.push(msg.t);
			}
			this.draw();
		}

		// A release sends hundreds of checks at once: draw at most once a frame.
		draw() {
			var self = this;
			if (this.frame || !this.data) return;
			this.frame = requestAnimationFrame(function () {
				self.frame = 0;
				if (self.isConnected) self.render();
			});
		}

		render() {
			var self = this, data = this.data;
			var empty = !data.players.some(function (p) { return p.checks.length; });
			var note = this.querySelector("[data-note]");
			note.hidden = !empty;
			this.querySelector("[data-chart]").hidden = empty;
			if (empty) {
				note.textContent = "No checks yet.";
				return;
			}
			var css = getComputedStyle(this);
			function color(name) { return css.getPropertyValue(name).trim(); }
			var totals = data.players.every(function (p) { return p.total; });
			this.querySelector("fieldset").hidden = !totals;
			var percent = totals && this.views.find(function (v) { return v.checked; }).value === "progress";
			var claimed = data.players.some(function (p) { return p.mine; });
			var segs = layout(data);

			var datasets = data.players.map(function (p, i) {
				var faded = claimed && !p.mine;
				var value = function (count) { return percent ? 100 * count / p.total : count; };
				var points = [];
				segs.forEach(function (g, k) {
					// Only y is NaN: Chart.js looks the visible points up by x.
					if (k) points.push({ x: g.x, y: NaN });
					var c = countAt(p.checks, g.s - 1), end = countAt(p.checks, g.e);
					points.push({ x: g.x, y: value(c) });
					for (; c < end; c++) points.push({ x: xOf(g, p.checks[c]), y: value(c + 1) });
					points.push({ x: g.x + g.w, y: value(c) });
				});
				return {
					label: p.name,
					data: points,
					hidden: self.off.has(p.slot),
					order: p.mine ? 0 : 1,
					borderColor: color("--c" + i % 8) + (faded ? "66" : ""),
					backgroundColor: color("--c" + i % 8),
					borderDash: DASHES[Math.min(i >> 3, DASHES.length - 1)],
					borderWidth: claimed && p.mine ? 3 : 2,
				};
			});

			if (!this.chart) this.chart = this.create();
			var chart = this.chart;
			chart.segs = segs;
			chart.busiest = busiestHour(data.players);
			chart.percent = percent;
			chart.colors = { accent: color("--accent"), line: color("--line"), bg: color("--bg"), muted: color("--muted") };
			chart.data.datasets = datasets;
			["x", "y"].forEach(function (axis) {
				chart.options.scales[axis].ticks.color = chart.colors.muted;
				chart.options.scales[axis].grid.color = chart.colors.line;
				chart.options.scales[axis].border.color = chart.colors.line;
			});
			chart.update("none");
			this.legend(datasets, claimed);
			this.busiest(chart.busiest);
		}

		create() {
			var options = {
				animation: false,
				maintainAspectRatio: false,
				parsing: false,
				stepped: true,
				interaction: { mode: "atTime", intersect: false },
				elements: { point: { radius: 0, hoverRadius: 0 } },
				scales: {
					x: {
						type: "linear", min: 0, max: WIDTH,
						grid: { display: false },
						border: {},
						ticks: { autoSkip: false, maxRotation: 0, callback: function (v, i, all) { return all[i].label; } },
						afterBuildTicks: function (axis) { axis.ticks = ticks(axis.chart.segs, axis.chart.width - 50); },
					},
					y: {
						beginAtZero: true,
						grid: {},
						border: { display: false },
						ticks: { precision: 0, callback: function (v) { return this.chart.percent ? v + "%" : v; } },
					},
				},
				plugins: {
					legend: { display: false },
					tooltip: {
						position: "cursor",
						itemSort: function (a, b) { return b.parsed.y - a.parsed.y; },
						callbacks: {
							title: function (items) {
								if (!items.length) return "";
								var t = timeAt(items[0].chart.segs, items[0].chart.cursor);
								return day(t) + " " + clock(t);
							},
							label: function (item) {
								return item.dataset.label + ": " + (item.chart.percent ? item.parsed.y.toFixed(1) + "%" : item.parsed.y);
							},
						},
					},
				},
			};
			return new Chart(this.querySelector("canvas"), { type: "line", data: { datasets: [] }, options: options, plugins: [backdrop] });
		}

		legend(datasets, claimed) {
			var self = this, list = this.querySelector("ul");
			// Made once, so that a check never takes the focus off a button.
			while (list.children.length < datasets.length) list.append(this.entry(list.children.length));
			this.data.players.forEach(function (p, i) {
				var button = list.children[i].firstChild, n = p.checks.length;
				button.setAttribute("aria-pressed", String(!self.off.has(p.slot)));
				button.children[0].style.borderColor = datasets[i].backgroundColor;
				button.children[0].style.borderTopStyle = datasets[i].borderDash.length ? "dashed" : "solid";
				button.children[1].textContent = p.name;
				button.children[1].style.fontWeight = claimed && p.mine ? 700 : "";
				button.children[2].textContent = p.total ? n + " / " + p.total + " (" + Math.floor(100 * n / p.total) + "%)" : n;
			});
		}

		entry(i) {
			var self = this, item = document.createElement("li"), button = document.createElement("button");
			button.type = "button";
			button.title = "Show or hide this player";
			button.append(document.createElement("i"), document.createElement("span"), document.createElement("strong"));
			button.addEventListener("click", function () {
				var slot = self.data.players[i].slot;
				if (!self.off.delete(slot)) self.off.add(slot);
				remember("checks:hidden:" + self.src, Array.from(self.off));
				self.draw();
			});
			item.append(button);
			return item;
		}

		busiest(hour) {
			var shares = this.data.players
				.map(function (p) { return { name: p.name, n: countAt(p.checks, hour.from + HOUR - 1) - countAt(p.checks, hour.from - 1) }; })
				.filter(function (s) { return s.n; })
				.sort(function (a, b) { return b.n - a.n; })
				.map(function (s) { return s.name + " " + s.n; });
			var count = document.createElement("strong"), who = document.createElement("span");
			count.textContent = hour.n + (hour.n === 1 ? " check" : " checks");
			who.className = "muted";
			who.textContent = " (" + shares.join(", ") + ")";
			this.querySelector(".busiest").replaceChildren("Busiest hour: " + day(hour.from) + " " + clock(hour.from) + " to " +
				clock(hour.from + HOUR) + ", ", count, who);
		}
	}
	customElements.define("checks-chart", ChecksChart);
})();
