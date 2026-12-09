package net

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/gorilla/websocket"
)

// ScopeStatusProtocol is optional on the existing authenticated sockets.
const ScopeStatusProtocol = "gb.scope.v1"

const scopeStatusTag = 2 // A browser notice is 1; readiness/completion is empty.

// ScopeStatus is a governor's current directory and race-wide AP pool at an
// actor boundary. Nil AP means unavailable. A difference between available
// and durable AP can occur after a legacy command that spends AP in memory.
type ScopeStatus struct {
	Boundary    string `json:"boundary"`
	Scope       string `json:"scope"`
	Path        string `json:"path"`
	Pool        string `json:"ap_pool"`
	AvailableAP *uint8 `json:"available_ap"`
	DurableAP   *uint8 `json:"durable_ap"`
}

type scopeWelcomer interface {
	WelcomeScopeSession(context.Context, *Session) error
}

// ScopeStatusRequested is fixed before the session is published.
func (s *Session) ScopeStatusRequested() bool { return s.scopeStatus }

// SubscribeScopeStatus queues the initial status before enabling later pushes.
// It is called by the actor after the welcome reply has been queued.
func (s *Session) SubscribeScopeStatus(status ScopeStatus) error {
	if err := s.sendScopeStatus(status); err != nil {
		return err
	}
	s.scopeSubscribed.Store(true)
	return nil
}

// SendScopeStatus queues a snapshot only after initial status was sent.
func (s *Session) SendScopeStatus(status ScopeStatus) {
	if s.scopeSubscribed.Load() {
		_ = s.sendScopeStatus(status)
	}
}

func (s *Session) sendScopeStatus(status ScopeStatus) error {
	if s.browserConsole {
		data, err := json.Marshal(status)
		if err != nil {
			return err
		}
		return s.enqueue(websocket.BinaryMessage, append([]byte{scopeStatusTag}, data...))
	}
	ap := "?"
	if status.AvailableAP != nil {
		ap = fmt.Sprint(*status.AvailableAP)
		if status.DurableAP == nil {
			ap += "; durable AP unavailable"
		} else if *status.DurableAP != *status.AvailableAP {
			ap += fmt.Sprintf("; saved %d", *status.DurableAP)
		}
	}
	return s.Send(fmt.Sprintf(" ( [%s] %s )\n", ap, status.Path))
}

// VisitScopeSubscribers releases the registry lock before visiting connections.
func (r *SessionRegistry) VisitScopeSubscribers(visit func(*Session)) {
	r.mu.RLock()
	var subscribers []*Session
	for _, s := range r.all {
		if s.scopeSubscribed.Load() && s.IsActive() {
			subscribers = append(subscribers, s)
		}
	}
	r.mu.RUnlock()
	for _, s := range subscribers {
		visit(s)
	}
}
