package tcp

import (
	"io"

	tcptr "github.com/cuihairu/croupier/core/transport/tcp"
)

// framing has moved to core/transport/tcp (capture C1 prerequisite); this file keeps
// package-private name forwarding, so mux_conn/server and in-package tests stay unchanged.

const (
	// FrameHeaderBytes / MaxFrameBytes forward the core-side framing constants (used by server_test).
	FrameHeaderBytes = tcptr.FrameHeaderBytes
	MaxFrameBytes    = tcptr.MaxFrameBytes
)

func writeFrame(w io.Writer, payload []byte) error { return tcptr.WriteFrame(w, payload) }

func readFrame(r io.Reader) ([]byte, error) { return tcptr.ReadFrame(r) }
