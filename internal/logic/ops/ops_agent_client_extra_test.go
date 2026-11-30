package ops

// Extra tests for agent_ops_client.go: the marshal / call / unmarshal error
// arms and success paths of the four methods UpdateProcess / SetSchedulePause /
// PushFile / GetSupervisorLog (previously entirely uncovered).
//
// Honest skip: the proto.Marshal error arm of GetSupervisorLog — the request
// body only has int32 fields, so Marshal always succeeds (a nil request is
// treated as an empty message and does not error either; see encode.go
// "nil is treated as an empty message").

import (
	"context"
	"testing"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// respCaller returns a preset valid protobuf response (used by the success paths).
type respCaller struct{ resp []byte }

func (c *respCaller) Call(_ context.Context, msgID uint32, _ []byte) (uint32, []byte, error) {
	return msgID, c.resp, nil
}

func mustResp(t *testing.T, m proto.Message) []byte {
	t.Helper()
	data, err := proto.Marshal(m)
	require.NoError(t, err)
	return data
}

func TestOpsClientWrapper_UpdateProcess_Arms(t *testing.T) {
	ctx := context.Background()

	// marshal arm (invalid UTF-8 string)
	w := &OpsClientWrapper{caller: &mockSessionCaller{}}
	_, err := w.UpdateProcess(ctx, &opsv1.UpdateProcessRequest{ProcessName: invalidUTF8})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "marshal update request failed")

	// call arm
	w = &OpsClientWrapper{caller: &errorCaller{errMsg: "conn lost"}}
	_, err = w.UpdateProcess(ctx, &opsv1.UpdateProcessRequest{ProcessName: "p"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "conn lost")

	// unmarshal arm
	w = &OpsClientWrapper{caller: &badDataCaller{}}
	_, err = w.UpdateProcess(ctx, &opsv1.UpdateProcessRequest{ProcessName: "p"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unmarshal update response failed")

	// success path
	w = &OpsClientWrapper{caller: &respCaller{resp: mustResp(t, &opsv1.UpdateProcessResponse{})}}
	resp, err := w.UpdateProcess(ctx, &opsv1.UpdateProcessRequest{ProcessName: "p"})
	require.NoError(t, err)
	require.NotNil(t, resp)
}

func TestOpsClientWrapper_SetSchedulePause_Arms(t *testing.T) {
	ctx := context.Background()

	w := &OpsClientWrapper{caller: &mockSessionCaller{}}
	_, err := w.SetSchedulePause(ctx, &opsv1.SchedulePauseRequest{ProcessName: invalidUTF8})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "marshal schedule pause request failed")

	w = &OpsClientWrapper{caller: &errorCaller{errMsg: "conn lost"}}
	_, err = w.SetSchedulePause(ctx, &opsv1.SchedulePauseRequest{ProcessName: "p"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "conn lost")

	w = &OpsClientWrapper{caller: &badDataCaller{}}
	_, err = w.SetSchedulePause(ctx, &opsv1.SchedulePauseRequest{ProcessName: "p"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unmarshal schedule pause response failed")

	w = &OpsClientWrapper{caller: &respCaller{resp: mustResp(t, &opsv1.SchedulePauseResponse{})}}
	resp, err := w.SetSchedulePause(ctx, &opsv1.SchedulePauseRequest{ProcessName: "p", Suspend: true})
	require.NoError(t, err)
	require.NotNil(t, resp)
}

func TestOpsClientWrapper_PushFile_Arms(t *testing.T) {
	ctx := context.Background()

	w := &OpsClientWrapper{caller: &mockSessionCaller{}}
	_, err := w.PushFile(ctx, &opsv1.PushFileRequest{Path: invalidUTF8})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "marshal push file request failed")

	w = &OpsClientWrapper{caller: &errorCaller{errMsg: "conn lost"}}
	_, err = w.PushFile(ctx, &opsv1.PushFileRequest{Path: "/etc/app.yaml"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "conn lost")

	w = &OpsClientWrapper{caller: &badDataCaller{}}
	_, err = w.PushFile(ctx, &opsv1.PushFileRequest{Path: "/etc/app.yaml"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unmarshal push file response failed")

	w = &OpsClientWrapper{caller: &respCaller{resp: mustResp(t, &opsv1.PushFileResponse{})}}
	resp, err := w.PushFile(ctx, &opsv1.PushFileRequest{Path: "/etc/app.yaml", Content: []byte("k: v")})
	require.NoError(t, err)
	require.NotNil(t, resp)
}

func TestOpsClientWrapper_GetSupervisorLog_Arms(t *testing.T) {
	ctx := context.Background()

	// call arm
	w := &OpsClientWrapper{caller: &errorCaller{errMsg: "conn lost"}}
	_, err := w.GetSupervisorLog(ctx, &opsv1.GetSupervisorLogRequest{MaxBytes: 1024})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "conn lost")

	// unmarshal arm
	w = &OpsClientWrapper{caller: &badDataCaller{}}
	_, err = w.GetSupervisorLog(ctx, &opsv1.GetSupervisorLogRequest{MaxBytes: 1024})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unmarshal supervisor log response failed")

	// success path
	w = &OpsClientWrapper{caller: &respCaller{resp: mustResp(t, &opsv1.GetSupervisorLogResponse{})}}
	resp, err := w.GetSupervisorLog(ctx, &opsv1.GetSupervisorLogRequest{MaxBytes: 1024})
	require.NoError(t, err)
	require.NotNil(t, resp)
}
