package server

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"

	"github.com/Rinsuind/alertyG/internal/metrics"
	"github.com/Rinsuind/alertyG/internal/types"
)

func (s *Server) handleDispatch(w http.ResponseWriter, r *http.Request) {
	s.logger.Debug("dispatch request received",
		"remote_addr", r.RemoteAddr,
		"content_type", r.Header.Get("Content-Type"),
		"content_length", r.ContentLength,
	)

	if ct := r.Header.Get("Content-Type"); ct != "" {
		mediaType, _, err := mime.ParseMediaType(ct)
		if err != nil || mediaType != "application/json" {
			s.logger.Warn("dispatch rejected: unsupported content type",
				"remote_addr", r.RemoteAddr,
				"content_type", ct,
			)
			metrics.DispatchesRejected.WithLabelValues("unsupported_media_type").Inc()
			http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
			return
		}
	}

	payload, err := decodeDispatchRequest(w, r)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			s.logger.Warn("dispatch rejected: body too large",
				"remote_addr", r.RemoteAddr,
				"limit", maxErr.Limit,
			)
			metrics.DispatchesRejected.WithLabelValues("body_too_large").Inc()
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		s.logger.Warn("dispatch rejected: invalid payload",
			"remote_addr", r.RemoteAddr,
			"error", err,
		)
		metrics.DispatchesRejected.WithLabelValues("invalid_payload").Inc()
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.logger.Debug("dispatch payload decoded",
		"receiver", payload.Receiver,
		"status", payload.Status,
		"group_key", payload.GroupKey,
		"alerts", len(payload.Alerts),
	)

	if s.notifier != nil {
		webhookURL, ok := s.notifier.Route(payload)
		if !ok || webhookURL == "" {
			metrics.GroupsDroppedNoRoute.Inc()
			s.logger.Warn("no route for alert group; dropping",
				"receiver", payload.Receiver,
				"group_key", payload.GroupKey,
				"group_labels", payload.GroupLabels,
			)
			w.WriteHeader(http.StatusAccepted)
			return
		}
		select {
		case s.lane(webhookURL) <- payload:
			metrics.QueueDepth.Inc()
		default:
			s.logger.Warn("dispatch rejected: delivery queue full",
				"receiver", payload.Receiver,
				"group_key", payload.GroupKey,
				"alerts", len(payload.Alerts),
			)
			metrics.DispatchesRejected.WithLabelValues("queue_full").Inc()
			http.Error(w, "delivery queue full, retry later", http.StatusTooManyRequests)
			return
		}
	}

	metrics.DispatchesReceived.Inc()
	s.logger.Info("dispatch accepted",
		"receiver", payload.Receiver,
		"status", payload.Status,
		"group_key", payload.GroupKey,
		"alerts", len(payload.Alerts),
	)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) lane(webhookURL string) chan types.Alertmanager {
	s.lanesMu.Lock()
	defer s.lanesMu.Unlock()
	lane, ok := s.lanes[webhookURL]
	if !ok {
		lane = make(chan types.Alertmanager, routeQueueSize)
		s.lanes[webhookURL] = lane
		s.workerWg.Add(1)
		go s.deliveryWorker(lane)
	}
	return lane
}

func (s *Server) deliveryWorker(lane <-chan types.Alertmanager) {
	defer s.workerWg.Done()
	for {
		select {
		case payload := <-lane:
			s.deliver(payload)
		case <-s.drain:
			for {
				select {
				case payload := <-lane:
					s.deliver(payload)
				default:
					return
				}
			}
		}
	}
}

func (s *Server) deliver(payload types.Alertmanager) {
	metrics.QueueDepth.Dec()
	ctx, cancel := context.WithTimeout(s.baseCtx, deliveryTimeout)
	defer cancel()
	if err := s.notifier.Notify(ctx, payload); err != nil {
		metrics.Deliveries.WithLabelValues("error").Inc()
		s.logger.Error("dispatch delivery failed",
			"receiver", payload.Receiver,
			"group_key", payload.GroupKey,
			"error", err,
		)
		return
	}
	metrics.Deliveries.WithLabelValues("ok").Inc()
}

func decodeDispatchRequest(w http.ResponseWriter, r *http.Request) (types.Alertmanager, error) {
	var req types.Alertmanager
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		return req, err
	}
	if dec.More() {
		return req, errors.New("body must contain a single JSON object")
	}
	if req.Version == "" {
		return req, errors.New("version is required")
	}
	if req.Receiver == "" {
		return req, errors.New("receiver is required")
	}
	if len(req.Alerts) == 0 {
		return req, errors.New("alerts must not be empty")
	}
	return req, nil
}
