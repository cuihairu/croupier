package tcp

import (
	"crypto/tls"
	"net"

	tcptr "github.com/cuihairu/croupier/core/transport/tcp"
)

// The TCP client was moved up to core/transport/tcp (capture C1 prerequisite: agents/* dependency
// direction forbids importing internal/, the transport surface belongs to core). This file keeps type aliases
// and private-name forwarding; mux_conn/server and same-package tests are unchanged; new code should use core/transport/tcp directly.

type (
	// Config transport config (alias for core/transport/tcp.Config).
	Config = tcptr.Config
	// Client is a request-response TCP transport client (core alias).
	Client = tcptr.Client
)

// NewClient establishes a connection and returns a client.
func NewClient(config *Config) (*Client, error) { return tcptr.NewClient(config) }

// Dial establishes a bare TCP/TLS connection.
func Dial(config *Config) (net.Conn, error) { return tcptr.Dial(config) }

func normalizeAddr(addr string) string { return tcptr.NormalizeAddr(addr) }

func createClientTLSConfig(config *Config) (*tls.Config, error) {
	return tcptr.CreateClientTLSConfig(config)
}
