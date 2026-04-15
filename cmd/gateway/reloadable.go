package main

import (
	"net/http"
	"sync/atomic"
)

type reloadableHandler struct {
	handler atomic.Value
}

func newReloadableHandler(initial http.Handler) *reloadableHandler {
	h := &reloadableHandler{}
	h.Update(initial)
	return h
}

func (h *reloadableHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	current, _ := h.handler.Load().(http.Handler)
	if current == nil {
		http.Error(w, "gateway handler unavailable", http.StatusServiceUnavailable)
		return
	}

	current.ServeHTTP(w, r)
}

func (h *reloadableHandler) Update(next http.Handler) {
	h.handler.Store(next)
}
