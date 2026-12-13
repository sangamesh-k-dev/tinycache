package server

import "tinycache/internal/commands"

// Handler delegates decoded command argument slices to the command registry.
type Handler struct {
	registry *commands.Registry
}

// NewHandler creates a Handler backed by reg.
func NewHandler(reg *commands.Registry) *Handler {
	return &Handler{registry: reg}
}

// Handle executes a single parsed command.
func (h *Handler) Handle(args [][]byte) commands.Result {
	return h.registry.Execute(args)
}
