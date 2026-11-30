package main

// main()'s error paths and parseAggregateKV boundaries (the happy path is already
// covered by TestMainEndToEnd). The fatalExit seam is replaced with a panic-style sentinel
// so fatalf paths containing os.Exit can be asserted in-process; stdout is injected via a
// read-only os.DevNull (writes always report EBADF, and its type satisfies *os.File).

import (
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/pluginpb"
)

// TestCodeGeneratorResponseMarshalPin pins the invariant that CodeGeneratorResponse
// (whose name + content are both string fields) always Marshals successfully -- the
// C-class exemption for main.go's Marshal(resp) error branch.
func TestCodeGeneratorResponseMarshalPin(t *testing.T) {
	resp := &pluginpb.CodeGeneratorResponse{
		File: []*pluginpb.CodeGeneratorResponse_File{
			{Name: proto.String("demo/v1/ping.croupier.json"), Content: proto.String("{}")},
		},
	}
	_, err := proto.Marshal(resp)
	require.NoError(t, err)
}

// fatalPanic replaces fatalExit with a panic-style stand-in and returns an assertion helper.
func fatalPanic(t *testing.T) func(t *testing.T, want string) {
	t.Helper()
	old := fatalExit
	fatalExit = func(format string, a ...any) {
		panic(fmt.Sprintf(format, a...))
	}
	t.Cleanup(func() { fatalExit = old })
	return func(t *testing.T, want string) {
		t.Helper()
		r := recover()
		require.NotNil(t, r, "expected fatalExit to fire")
		require.Contains(t, r, want)
	}
}

func withStdin(t *testing.T, data []byte) {
	t.Helper()
	stdinR, stdinW, err := os.Pipe()
	require.NoError(t, err)
	_, err = stdinW.Write(data)
	require.NoError(t, err)
	require.NoError(t, stdinW.Close())
	old := os.Stdin
	os.Stdin = stdinR
	t.Cleanup(func() { os.Stdin = old; _ = stdinR.Close() })
}

// withStdinReadError uses a directory fd as stdin: Read on a directory always reports EISDIR.
func withStdinReadError(t *testing.T) {
	t.Helper()
	dirFile, err := os.Open(os.TempDir())
	require.NoError(t, err)
	old := os.Stdin
	os.Stdin = dirFile
	t.Cleanup(func() { os.Stdin = old; _ = dirFile.Close() })
}

func TestMainReadStdinError(t *testing.T) {
	expect := fatalPanic(t)
	withStdinReadError(t)

	defer expect(t, "read stdin")
	main()
}

func TestMainBadStdinUnmarshal(t *testing.T) {
	expect := fatalPanic(t)
	withStdin(t, []byte{0xff, 0xff, 0xff, 0xff})

	defer expect(t, "unmarshal CodeGeneratorRequest")
	main()
}

func TestMainStdoutWriteError(t *testing.T) {
	expect := fatalPanic(t)
	data, err := proto.Marshal(buildTestRequest())
	require.NoError(t, err)
	withStdin(t, data)

	roFile, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	require.NoError(t, err)
	oldOut := os.Stdout
	os.Stdout = roFile
	t.Cleanup(func() { os.Stdout = oldOut; _ = roFile.Close() })

	defer expect(t, "write stdout")
	main()
}

func TestParseAggregateKVLeadingSeparators(t *testing.T) {
	// Leading separators: consumed by the skip segment at the top of the loop (the trailing
	// cleanup loop only handles trailing separators; the top skip fires only on malformed leading input).
	got := parseAggregateKV(`{, a: 1}`)
	require.Equal(t, map[string]string{"a": "1"}, got)
}

func TestParseAggregateKVOnlySeparators(t *testing.T) {
	// All separators: the skip segment consumes to i>=len(src), triggering the break after the skip segment.
	require.Empty(t, parseAggregateKV(`{,,}`))
}

func TestParseAggregateKVSpaceBeforeColon(t *testing.T) {
	// Spaces between the field name and colon are consumed by the skip-to-colon segment.
	got := parseAggregateKV(`{a : 1}`)
	require.Equal(t, map[string]string{"a": "1"}, got)
}

func TestParseAggregateKVTrailingSeparator(t *testing.T) {
	// Trailing separators are consumed by the post-value cleanup skip segment and correctly ignored.
	got := parseAggregateKV(`{risk: "high",}`)
	require.Equal(t, map[string]string{"risk": "high"}, got)
}

func TestParseAggregateKVValuelessField(t *testing.T) {
	// Field name with no colon and no value: skip-to-colon runs to i==len and breaks before the value segment.
	got := parseAggregateKV(`{risk}`)
	require.Empty(t, got)
}

func TestParseAggregateKVMixedValidAndValueless(t *testing.T) {
	// Valid field first, valueless field after: the valueless field is dropped and the valid one kept.
	got := parseAggregateKV(`{risk: "low", orphan}`)
	require.Equal(t, map[string]string{"risk": "low"}, got)
}
