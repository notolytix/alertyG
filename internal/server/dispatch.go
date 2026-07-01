package server

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"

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
			http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
			return
		}
	}

	payload, err := decodeDispatchRequest(w, r)
	if err != nil {
		s.logger.Warn("dispatch rejected: invalid payload",
			"remote_addr", r.RemoteAddr,
			"error", err,
		)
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
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			ctx, cancel := context.WithTimeout(s.baseCtx, deliveryTimeout)
			defer cancel()
			if err := s.notifier.Notify(ctx, payload); err != nil {
				s.logger.Error("dispatch delivery failed",
					"receiver", payload.Receiver,
					"group_key", payload.GroupKey,
					"error", err,
				)
			}
		}()
	}

	s.logger.Info("dispatch accepted",
		"receiver", payload.Receiver,
		"status", payload.Status,
		"group_key", payload.GroupKey,
		"alerts", len(payload.Alerts),
	)
	w.WriteHeader(http.StatusAccepted)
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
