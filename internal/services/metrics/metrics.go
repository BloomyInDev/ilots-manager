// Package metrics exposes the server's state to Prometheus. Most values are read at scrape time
// from the services themselves, so nothing here can drift from what the pages show.
package metrics

import (
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/bloomyindev/ilots-manager/internal/services/modules"
)

// Sources are read on each scrape.
type Sources struct {
	Rooms   func() (int, error)
	Awake   func() []string
	Online  func(roomID string) int
	Modules func() []*modules.Module
}

type Metrics struct {
	registry *prometheus.Registry
	events   *prometheus.CounterVec
}

func New(src Sources) *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		events: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "ilots_events_recorded_total",
			Help: "Events written to the event log since startup, by type."}, []string{"type"}),
	}
	m.registry.MustRegister(m.events, collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}), &state{src})
	return m
}

func (m *Metrics) Recorded(typ string) { m.events.WithLabelValues(typ).Inc() }

// Handler serves the metrics to a request carrying "Authorization: Bearer <token>".
func (m *Metrics) Handler(token string) http.Handler {
	want := sha256.Sum256([]byte(token))
	metrics := promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		// Hashing first makes the comparison constant-time whatever the lengths.
		sum := sha256.Sum256([]byte(got))
		if !bearer || subtle.ConstantTimeCompare(sum[:], want[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		metrics.ServeHTTP(w, r)
	})
}

var (
	roomsDesc    = prometheus.NewDesc("ilots_rooms", "Rooms on the server.", nil, nil)
	awakeDesc    = prometheus.NewDesc("ilots_rooms_awake", "Rooms whose MultiServer runs.", nil, nil)
	onlineDesc   = prometheus.NewDesc("ilots_players_online", "Slots with a client connected, all rooms.", nil, nil)
	callsDesc    = prometheus.NewDesc("ilots_module_calls_total", "Calls into a module since startup.", []string{"module"}, nil)
	failuresDesc = prometheus.NewDesc("ilots_module_failures_total", "Module calls that failed since startup.", []string{"module"}, nil)
	busyDesc     = prometheus.NewDesc("ilots_module_call_seconds_total", "Time spent in a module's calls since startup.", []string{"module"}, nil)
)

type state struct{ src Sources }

func (s *state) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{roomsDesc, awakeDesc, onlineDesc, callsDesc, failuresDesc, busyDesc} {
		ch <- d
	}
}

func (s *state) Collect(ch chan<- prometheus.Metric) {
	if n, err := s.src.Rooms(); err == nil {
		ch <- prometheus.MustNewConstMetric(roomsDesc, prometheus.GaugeValue, float64(n))
	} else {
		slog.Error("metrics: count rooms", "err", err)
	}
	awake := s.src.Awake()
	online := 0
	for _, id := range awake {
		online += s.src.Online(id)
	}
	ch <- prometheus.MustNewConstMetric(awakeDesc, prometheus.GaugeValue, float64(len(awake)))
	ch <- prometheus.MustNewConstMetric(onlineDesc, prometheus.GaugeValue, float64(online))
	for _, m := range s.src.Modules() {
		st := m.Stats()
		ch <- prometheus.MustNewConstMetric(callsDesc, prometheus.CounterValue, float64(st.Calls), m.ID)
		ch <- prometheus.MustNewConstMetric(failuresDesc, prometheus.CounterValue, float64(st.Failures), m.ID)
		ch <- prometheus.MustNewConstMetric(busyDesc, prometheus.CounterValue, st.Busy.Seconds(), m.ID)
	}
}
