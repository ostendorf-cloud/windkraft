// SPDX-License-Identifier: Elastic-2.0

package metrics

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/ostendorf-cloud/windkraft/internal/incoming"
)

// Incoming counts the deliveries of the sources and the writes to issues. The
// labels are the kind (github, linear) and the result, which are bounded.
type Incoming struct {
	deliveries *prometheus.CounterVec
	reports    *prometheus.CounterVec
}

var _ incoming.Observer = (*Incoming)(nil)

// NewIncoming returns the counters. Call Register to expose them.
func NewIncoming() *Incoming {
	return &Incoming{
		deliveries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "windkraft_incoming_deliveries_total",
			Help: "Issues that reached windkraft, by kind and result: ok, ignored, unauthorized or error. Per process.",
		}, []string{"kind", "result"}),
		reports: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "windkraft_incoming_reports_total",
			Help: "Writes of the status comment, by kind and result: ok or error. Per process.",
		}, []string{"kind", "result"}),
	}
}

// Delivery implements incoming.Observer.
func (i *Incoming) Delivery(kind, result string) { i.deliveries.WithLabelValues(kind, result).Inc() }

// Report implements incoming.Observer.
func (i *Incoming) Report(kind, result string) { i.reports.WithLabelValues(kind, result).Inc() }

// Register adds the counters to the registry.
func (i *Incoming) Register(reg prometheus.Registerer) { reg.MustRegister(i.deliveries, i.reports) }
