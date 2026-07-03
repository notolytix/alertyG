package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	DispatchesReceived = promauto.NewCounter(prometheus.CounterOpts{
		Name: "alertyg_dispatches_received_total",
		Help: "Alertmanager webhook payloads accepted for delivery.",
	})
	DispatchesRejected = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "alertyg_dispatches_rejected_total",
		Help: "Dispatch requests rejected before delivery, by reason.",
	}, []string{"reason"})
	Deliveries = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "alertyg_deliveries_total",
		Help: "Delivery outcomes per alert group, by result.",
	}, []string{"result"})
	QueueDepth = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "alertyg_delivery_queue_depth",
		Help: "Alert groups currently waiting across all per-route delivery queues.",
	})
	GroupsDroppedNoRoute = promauto.NewCounter(prometheus.CounterOpts{
		Name: "alertyg_groups_dropped_no_route_total",
		Help: "Alert groups dropped because no route matched.",
	})
	Retries = promauto.NewCounter(prometheus.CounterOpts{
		Name: "alertyg_webhook_retries_total",
		Help: "Webhook send attempts beyond the first, per operation.",
	})
)
