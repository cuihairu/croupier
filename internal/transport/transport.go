// Package transport is a transport-layer abstraction (shim). The implementation has been
// consolidated into core/transport (capture C1 prerequisite: agents/* must not import
// internal/, so the channel-facing code belongs in core); this package keeps type aliases and constant forwarding, so existing import paths on the internal side do not change, and new code should use core/transport directly.
package transport

import "github.com/cuihairu/croupier/core/transport"

// Kind identifies a transport implementation.
type Kind = transport.Kind

const (
	KindTCP = transport.KindTCP
)

// Handler handles a request and returns the response body.
type Handler = transport.Handler

// HandlerFunc adapts a function to Handler.
type HandlerFunc = transport.HandlerFunc

// Client is a request-response transport client.
type Client = transport.Client

// Server is a request-response transport server.
type Server = transport.Server

// SessionCaller sends a request over an established TCP session and returns the response.
type SessionCaller = transport.SessionCaller
